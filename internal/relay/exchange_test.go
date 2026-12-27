package relay

import (
	"bytes"
	"context"
	"crypto/x509"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"testing"
)

// The server received the sale result, but the client only saw half of its acknowledgement.
// Compare retries on the wire and count writes on the synthetic register independently.
func TestExchangeLostAcknowledgement(t *testing.T) {
	d := &simulatedUSB{code: 199}
	s := testNative(t, d, t.TempDir()+"/ledger")
	if s.response(trialCommand(0)) == nil {
		t.Fatal("cannot open synthetic shift")
	}
	commands := make(chan []byte, 1)
	requests := make(chan []byte, 1)
	srv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, err := io.ReadAll(r.Body)
		if err != nil || r.Method != http.MethodPost || r.Header.Get("Content-Type") != "application/json" {
			t.Error("invalid exchange request")
		}
		requests <- body
		w.Header().Set("Content-Type", "application/json")
		w.Write(<-commands)
	}))
	defer srv.Close()
	roots := x509.NewCertPool()
	roots.AddCert(srv.Certificate())
	client := newTrainingRelay(Connection{ExchangeURL: srv.URL, Token: "synthetic"}, roots)
	defer client.http.CloseIdleConnections()

	poll := func(raw []byte) []byte {
		t.Helper()
		commands <- raw
		ok := client.exchangeWith(t.Context(), func(_ context.Context, list []command) {
			s.process(client, list)
		})
		if !ok || s.err != "" || len(requests) != 1 {
			t.Fatal("exchange failed", s.err)
		}
		return <-requests
	}
	packet := func(cmd command) []byte {
		t.Helper()
		body, err := json.Marshal(object{"commands": []command{cmd}})
		if err != nil {
			t.Fatal(err)
		}
		return body
	}

	poll(packet(trialCommand(1)))
	poll(packet(nativePoll(1)))
	first := poll([]byte(`{"commands":`))
	again := poll([]byte(`{"commands":[]}`))
	var sent struct{ Results []reply }
	if json.Unmarshal(first, &sent) != nil || len(sent.Results) != 1 || sent.Results[0].ID != trialCommand(1).ID ||
		sent.Results[0].Data["uuid"] != trialCommand(1).ID || !bytes.Contains(first, []byte(`"status":"ready"`)) {
		t.Fatal("missing original proof")
	}
	if !bytes.Equal(first, again) || len(client.pending) != 0 || len(d.docs) != 2 || d.reads != 0 {
		t.Fatal("changed retry, duplicate sale or unnecessary device read")
	}
	t.Log("one shift opening, one sale, two identical deliveries of the same proof")
}

func TestMixedBatchStopsBeforeUSB(t *testing.T) {
	d := &simulatedUSB{code: 199}
	s := testNative(t, d, t.TempDir()+"/ledger")
	if s.response(trialCommand(0)) == nil {
		t.Fatal("opening")
	}
	s.invoke = func(nativeJob, func(nativeAnswer) bool) nativeAnswer {
		t.Fatal("unexpected USB access")
		return nativeAnswer{}
	}
	r := &relay{}
	s.process(r, []command{{ID: id, Device: benchDevice, Action: "state"}, trialCommand(1)})
	if len(d.docs) != 1 || !s.stopped || s.err != "unexpected_command" || len(r.pending) != 0 {
		t.Fatal("ambiguous batch accepted")
	}
}
