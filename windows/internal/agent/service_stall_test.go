package agent

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"os"
	"path/filepath"
	"testing"
	"testing/synctest"
	"time"
)

// A successful setup probe and a running process do not prove that the one
// worker is responsive. Withhold an exchange or a DLL return independently.
func TestControlDuringStallAndAfterLateReturn(t *testing.T) {
	for _, stage := range []string{"exchange", "dll after intent"} {
		t.Run(stage, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) { checkStalledExchange(t, stage) })
		})
	}
}

func TestIdleRequestKeepsFirstCallerAndExpiresAtDeadline(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		q := make(chan IdleRequest, 1)
		var winner string
		QueueIdle(q, func(func()) { winner = "first" })
		QueueIdle(q, func(func()) { winner = "second" })
		time.Sleep(IdleResponseWindow - time.Nanosecond)
		(<-q)(func() {})
		if winner != "first" || len(q) != 0 {
			t.Fatal("pending request replaced")
		}
		QueueIdle(q, func(func()) { t.Fatal("stale event") })
		time.Sleep(IdleResponseWindow)
		(<-q)(func() {})
		QueueIdle(q, func(func()) { winner = "fresh" })
		(<-q)(func() {})
		if winner != "fresh" {
			t.Fatal("fresh request lost")
		}
	})
}

func checkStalledExchange(t *testing.T, stage string) {
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	a := sampleAccess()
	j := Journal{Dir: t.TempDir()}
	original := sale(t)
	path := filepath.Join(j.Dir, original.ID)
	state := Command{ID: "55555555-2222-4222-9222-555555555555", Action: "state", Device: a.Device, Serial: a.Serial, Expires: original.Expires}
	controls := NewServiceControls()
	blocked, release, done := make(chan struct{}), make(chan struct{}), make(chan struct{})
	var submitted, reads, polls, stops, answers int
	var before []byte
	c := NewCloud()
	net := &idleTransport{}
	net.transport = func(r *http.Request) (*http.Response, error) {
		var body object
		if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
			return nil, err
		}
		if id := body["service_receipt_id"]; id != nil {
			raw, _ := json.Marshal(object{"service_serial": a.Serial, "commands": []Command{}, "service_receipt_id": id, "service_request_id": body["service_request_id"]})
			return response(200, string(raw))
		}
		if body["token"] != a.Token || body["service_serial"] != a.Serial {
			t.Error("changed service binding")
		}
		x := exchange{Serial: a.Serial, Commands: []Command{}}
		switch {
		case body["service_probe"] == true:
		case len(body["results"].([]any)) > 0:
			item := body["results"].([]any)[0].(object)
			switch item["id"] {
			case original.ID:
				if item["service_stop"] != "unresolved_document" {
					t.Error("uncertain receipt reported as completed")
				}
				x.StopAck = original.ID
				stops++
			case state.ID:
				if item["data"].(object)["serial"] != a.Serial {
					t.Error("wrong register")
				}
				answers++
			default:
				t.Error("unexpected reply")
			}
		default:
			polls++
			if polls == 1 {
				if stage == "exchange" {
					close(blocked)
					<-release
				} else {
					x.Commands = []Command{original}
				}
			} else if net.closed == 1 && reads == 0 && stage == "exchange" {
				x.Commands = []Command{state}
			}
		}
		raw, _ := json.Marshal(x)
		return response(200, string(raw))
	}
	c.client.Transport = net
	invoke := func(_ context.Context, serial string, cmd Command) Reply {
		if serial != a.Serial {
			t.Error("different register")
		}
		switch cmd.ID {
		case original.ID:
			submitted++
			if submitted == 1 {
				close(blocked)
				<-release
			}
		case state.ID:
			reads++
			return Reply{ID: state.ID, Data: object{"serial": a.Serial}}
		default:
			t.Error("unexpected USB action")
		}
		return unknown(cmd.ID)
	}
	go func() {
		defer close(done)
		c.RunControlled(ctx, a, j, invoke, func() (Access, error) { return a, nil }, controls)
	}()
	select {
	case <-blocked:
	case <-time.After(5 * time.Second):
		t.Fatal("failed to enter stall")
	}
	if stage != "exchange" {
		var err error
		before, err = os.ReadFile(path + ".intent")
		if err != nil || len(before) == 0 || ReadyForReplacement(j.Dir, a) {
			t.Fatal("intent missing or replaceable")
		}
	}
	callbacks := 0
	controls.QueueLink(func(renew func()) { callbacks++; renew() })
	controls.QueueLink(func(func()) { t.Error("replaced a pending request") })
	if !c.Bound(ctx, a) {
		t.Fatal("synthetic setup probe")
	}
	// The fake DLL deliberately stays blocked beyond the existing child timeout.
	time.Sleep(2*time.Minute + time.Second)
	synctest.Wait()
	if callbacks != 0 || net.closed != 0 || len(controls.link) != 1 || polls != 1 || reads != 0 || submitted > 1 {
		t.Fatal("second worker or premature acknowledgement")
	}
	close(release)
	time.Sleep(4 * time.Second)
	synctest.Wait()
	if callbacks != 0 || len(controls.link) != 0 || net.closed != 0 || polls < 2 {
		t.Fatal("late control was not discarded on the next empty poll")
	}
	if stage == "exchange" {
		controls.QueueLink(func(func()) { callbacks++ })
		time.Sleep(3 * time.Second)
		synctest.Wait()
		if callbacks != 1 || net.closed != 0 || reads != 0 {
			t.Fatal("fresh probe did not distinguish an idle worker from a reconnect")
		}
		controls.QueueLink(func(renew func()) { renew() })
		time.Sleep(4 * time.Second)
		synctest.Wait()
	}
	cancel()
	<-done
	if stage == "exchange" {
		if net.closed != 1 || submitted != 0 || reads != 1 || answers != 1 || stops != 0 {
			t.Fatal("no fresh response on the original connection", net.closed, submitted, reads, answers, stops)
		}
		return
	}
	after, err := os.ReadFile(path + ".intent")
	if err != nil || !bytes.Equal(before, after) || stops != 1 || submitted != 1 || reads != 0 || answers != 0 || ReadyForReplacement(j.Dir, a) {
		t.Fatal("lost intent, stop or single-executor guarantee", submitted, stops, reads)
	}
	if _, err = os.Stat(path + ".answer"); !os.IsNotExist(err) {
		t.Fatal("invented answer")
	}
	if replay := j.execute(t.Context(), a, original, invoke); replay.Data != nil || submitted != 1 {
		t.Fatal("a late return permitted a second submission")
	}
}
