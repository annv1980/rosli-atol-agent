package agent

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"os"
	"testing"
	"testing/synctest"
	"time"
)

func TestRunPersistentFailureYieldsToIndependentSaleAndRestoresDelivery(t *testing.T) {
	for _, kind := range []string{"sell", "sellReturn"} {
		for _, result := range []string{"ready", "stop", "no_fd"} {
			for _, fault := range []string{"500", "503", "broken", "bad_ack", "lost"} {
				t.Run(kind+"/"+result+"/"+fault, func(t *testing.T) {
					synctest.Test(t, func(t *testing.T) {
						a, j := sampleAccess(), Journal{t.TempDir()}
						c, b := sale(t), sale(t)
						c.Request.Tasks[0]["type"] = kind
						b.ID, b.Request.UUID = a.ID, a.ID
						peer := &claimPeer{}
						d := &successiveSales{last: 9}
						if result != "no_fd" {
							*b.Guard.FD = 10
						}
						var original Reply
						var calls, failures, empty int
						issued, second, done := false, false, false
						ctx, cancel := context.WithTimeout(t.Context(), 15*time.Minute)
						defer cancel()
						cloud := NewCloud()
						cloud.client.Timeout = 0
						cloud.client.Transport = peer.serve(t, a, transport(func(req *http.Request) (*http.Response, error) {
							var body struct {
								Results []Reply
								Probe   bool `json:"service_probe"`
							}
							if json.NewDecoder(req.Body).Decode(&body) != nil || body.Results == nil {
								t.Fatal("request")
							}
							packet := exchange{Serial: a.Serial, Commands: []Command{}}
							switch {
							case body.Probe:
								if issued || len(body.Results) != 0 {
									t.Fatal("auth")
								}
							case !issued:
								issued = true
								packet.Commands = []Command{c}
							case len(body.Results) == 0:
								empty++
								if failures < 2 {
									t.Fatal("isolated loss was not retried")
								}
								if !second {
									second = true
									packet.Commands = []Command{b}
								}
							case len(body.Results) == 1 && body.Results[0].ID == b.ID:
								if !second || done || failures >= 120 || body.Results[0].Data["uuid"] != b.ID {
									t.Fatal("B not independent")
								}
								done = true
							case len(body.Results) == 1 && body.Results[0].ID == c.ID:
								r := body.Results[0]
								if failures == 0 {
									original = r
								}
								if fingerprint(r) != fingerprint(original) || (r.Data != nil) != (result == "ready") {
									t.Fatal("changed original")
								}
								failures++
								if failures == 120 {
									cancel()
								}
								switch fault {
								case "500":
									return response(500, "")
								case "503":
									return response(503, "")
								case "broken":
									return response(200, "{")
								case "bad_ack":
									packet.StopAck = b.ID
								case "lost":
									return nil, io.ErrUnexpectedEOF
								}
							default:
								t.Fatal("unexpected work")
							}
							raw, _ := json.Marshal(packet)
							return response(200, string(raw))
						}))
						cloud.Run(ctx, a, j, func(_ context.Context, s string, cmd Command) Reply {
							if cmd.Action != "submit" {
								t.Fatal("unexpected USB")
							}
							if cmd.ID == c.ID {
								calls++
								if result == "no_fd" {
									return unknown(c.ID)
								}
								r := perform(d, s, cmd)
								if result == "stop" {
									return unknown(c.ID)
								}
								return r
							}
							if cmd.ID != b.ID {
								t.Fatal("foreign receipt")
							}
							return perform(d, s, cmd)
						}, func() (Access, error) { return a, nil })
						if !done || calls != 1 || peer.attempts != 2 || d.last != *b.Guard.FD+1 || failures != 120 || empty == 0 {
							t.Fatalf("calls=%d head=%d failures=%d empty=%d", calls, d.last, failures, empty)
						}
						assertRestoredReply(t, a, j, original)
						t.Logf("A calls=%d FDs=%d B calls=1 FDs=1 failures=%d independent polls=%d", calls, *b.Guard.FD-9, failures, empty)
					})
				})
			}
		}
	}
}

func assertRestoredReply(t *testing.T, a Access, j Journal, original Reply) {
	t.Helper()
	info, err := os.Stat(j.deliveryPath(original))
	if err != nil || info.Size() != 0 {
		t.Fatal("missing or unsafe delivery marker")
	}
	other := a
	other.Serial = "000124"
	if len(j.pendingDeliveries(other).waiting) > 0 {
		t.Fatal("delivered to another register")
	}
	check := func(r Reply) {
		if fingerprint(r) != fingerprint(original) {
			t.Fatal("delivery changed after restart")
		}
	}
	ack := ""
	if original.Stop != "" {
		ack = original.ID
	}
	// A normal poll with no result request is sufficient to retry a deferred reply.
	runSession(t, a, Journal{j.Dir}, noDevice(t), exchangeTurn{}, exchangeTurn{receive: check, lost: true}, exchangeTurn{receive: check, stopAck: ack})
	if len(j.pendingDeliveries(a).waiting) != 0 {
		t.Fatal("accepted reply still pending")
	}
	runSession(t, a, Journal{j.Dir}, noDevice(t), exchangeTurn{}, exchangeTurn{})
}

func TestUnauthorizedDeliveryNeverYieldsWork(t *testing.T) {
	a, j, c := sampleAccess(), Journal{t.TempDir()}, sale(t)
	r := j.execute(t.Context(), a, c, invokeFake(&fakeDevice{}))
	var q deliveries
	for _, status := range []int{401, 403, 401, 403} {
		p := q.next(j, a, []Reply{r}, []Reply{r}, status)
		if len(p) != 1 || len(q.waiting) != 0 || fingerprint(p[0]) != fingerprint(r) {
			t.Fatal(status)
		}
	}
}

func TestDeliveryOnlyRestoresAnIntactAnswerAndRetiresOlderStop(t *testing.T) {
	a, j, c := sampleAccess(), Journal{t.TempDir()}, sale(t)
	pending := j.execute(t.Context(), a, c, func(context.Context, string, Command) Reply { return unknown(c.ID) })
	pending.JournalError = journalError
	j.markDelivery(pending)
	if q := j.pendingDeliveries(a); len(q.waiting) != 1 || q.waiting[0].JournalError != journalError {
		t.Fatal("cause lost")
	}
	e := specimen(c.ID, false)
	r := j.recoverMissing(t.Context(), a, resultOf(c), func(_ context.Context, s string, cmd Command) Reply { return inspectReceipt(e, s, cmd, *cmd.check) }, pending)
	if r.Data == nil || len(j.pendingDeliveries(a).waiting) != 0 {
		t.Fatal("older stop overtook original result")
	}
	j.markDelivery(r)
	if q := j.pendingDeliveries(a); len(q.waiting) != 1 || fingerprint(q.waiting[0]) != fingerprint(r) {
		t.Fatal("recovered reply missing")
	}
	j.acknowledge(r)
	if len(j.pendingDeliveries(a).waiting) != 0 {
		t.Fatal("retired cause reappeared")
	}
	clean := Journal{t.TempDir()}
	answer := clean.execute(t.Context(), a, c, invokeFake(&fakeDevice{}))
	clean.markDelivery(answer)
	if err := os.WriteFile(clean.Dir+"/"+c.ID+".answer", []byte("{"), 0600); err != nil {
		t.Fatal(err)
	}
	if len(clean.pendingDeliveries(a).waiting) != 0 {
		t.Fatal("fabricated a reply from damaged storage")
	}
}
