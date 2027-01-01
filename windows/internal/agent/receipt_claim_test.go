package agent

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"regexp"
	"strings"
	"testing"
	"testing/synctest"
)

// An authenticated peer consumes each receipt once, independently of
// the presence or contents of the service's local journal.
type claimPeer struct {
	issued   map[string]bool
	reply    string
	attempts int
}

func (p *claimPeer) serve(t *testing.T, a Access, next http.RoundTripper) transport {
	requestID := regexp.MustCompile("^[A-Z2-7]{26}$")
	var last string
	return transport(func(req *http.Request) (*http.Response, error) {
		data, err := io.ReadAll(req.Body)
		var b object
		if err != nil || json.Unmarshal(data, &b) != nil || b["token"] != a.Token || b["service_serial"] != a.Serial || req.URL.String() != api+a.Public+"/exchange" {
			t.Fatal("wrong peer")
		}
		id, claim := b["service_receipt_id"].(string)
		key, _ := b["service_request_id"].(string)
		if !claim {
			if b["service_probe"] == false {
				last = key
			}
			req.Body = io.NopCloser(strings.NewReader(string(data)))
			return next.RoundTrip(req)
		}
		if key == "" || key != last || !requestID.MatchString(key) || b["service_probe"] != true || len(b) != 6 || len(b["results"].([]any)) != 0 || !uuid.MatchString(id) {
			t.Fatal("invalid claim")
		}
		p.attempts++
		if p.issued == nil {
			p.issued = map[string]bool{}
		}
		if p.issued[id] {
			return response(409, "")
		}
		p.issued[id] = true
		ack := object{"service_serial": a.Serial, "commands": []Command{}, "service_request_id": key, "service_receipt_id": id}
		switch p.reply {
		case "lost":
			return nil, io.ErrUnexpectedEOF
		case "legacy":
			delete(ack, "service_receipt_id")
			delete(ack, "service_request_id")
		case "other":
			ack["service_receipt_id"] = a.ID
		case "serial":
			ack["service_serial"] = "1"
		case "stale":
			ack["service_request_id"] = key + "1"
		case "batch":
			ack["commands"] = []Command{sale(t)}
		case "missing":
			delete(ack, "commands")
		case "auth":
			return response(403, "")
		}
		raw, _ := json.Marshal(ack)
		return response(200, string(raw))
	})
}

func TestRunLostJournalNeverRegistersReplayedReceipt(t *testing.T) {
	for _, kind := range []string{"sell", "sellReturn"} {
		for _, first := range []string{"no_fd", "lost", "success", "claim_lost"} {
			for _, newer := range []bool{false, true} {
				for _, stale := range []bool{false, true} {
					t.Run(fmt.Sprintf("%s/%s/newer=%t/stale=%t", kind, first, newer, stale), func(t *testing.T) {
						synctest.Test(t, func(t *testing.T) {
							a := sampleAccess()
							c, b := sale(t), sale(t)
							c.Request.Tasks[0]["type"] = kind
							b.ID, b.Request.UUID = a.ID, a.ID
							peer := &claimPeer{}
							if first == "claim_lost" {
								peer.reply = "lost"
							}
							head, calls, docs := 9, 0, 0
							invoke := func(_ context.Context, s string, cmd Command) Reply {
								if cmd.ID != c.ID || cmd.Action != "submit" {
									t.Fatal("unexpected A operation")
								}
								d := &successiveSales{last: head}
								if stale {
									d.last = 9
								}
								r := perform(d, s, cmd)
								calls += d.writes
								if first != "no_fd" {
									docs += d.writes
									head += d.writes
								}
								if first == "success" {
									return r
								}
								return unknown(cmd.ID)
							}
							stop := func(r Reply) {
								if r.ID != c.ID || r.Stop != "unresolved_document" || r.Data != nil {
									t.Fatal("false proof")
								}
							}
							check, ack := stop, c.ID
							if first == "success" {
								check = func(r Reply) {
									if r.Data["uuid"] != c.ID {
										t.Fatal("wrong A")
									}
								}
								ack = ""
							}
							runWithPeer(t, a, Journal{t.TempDir()}, invoke, peer, exchangeTurn{issue: &c}, exchangeTurn{receive: check, lost: true}, exchangeTurn{receive: check, stopAck: ack})
							peer.reply = ""
							if newer {
								head++
							}
							fresh := Journal{t.TempDir()}
							result := resultOf(c)
							runWithPeer(t, a, fresh, noDevice(t), peer, exchangeTurn{issue: &result}, exchangeTurn{receive: func(r Reply) {
								if r.ID != c.ID || r.Error != "result_not_found" {
									t.Fatal("unexpected lookup")
								}
							}})
							runWithPeer(t, a, fresh, invoke, peer, exchangeTurn{issue: &c}, exchangeTurn{receive: stop, stopAck: c.ID})
							expectedCalls, expectedDocs := 1, 1
							if first == "claim_lost" {
								expectedCalls = 0
							}
							if first == "no_fd" || first == "claim_lost" {
								expectedDocs = 0
							}
							if calls != expectedCalls || docs != expectedDocs || peer.attempts != 2 {
								t.Fatalf("A calls=%d FDs=%d claims=%d", calls, docs, peer.attempts)
							}
							*b.Guard.FD = head
							d := &successiveSales{last: head}
							runWithPeer(t, a, fresh, func(_ context.Context, s string, c Command) Reply { return perform(d, s, c) }, peer, exchangeTurn{issue: &b}, exchangeTurn{receive: func(r Reply) {
								if r.Data["uuid"] != b.ID {
									t.Fatal("missing B")
								}
							}})
							if d.writes != 1 || d.last != head+1 || peer.attempts != 3 {
								t.Fatal("B not independent")
							}
							t.Logf("A calls=%d FDs=%d B calls=%d FDs=%d", calls, docs, d.writes, d.last-head)
						})
					})
				}
			}
		}
	}
}

func TestOnlyExactSingleReceiptClaimAllowsUSB(t *testing.T) {
	for _, fault := range []string{"lost", "legacy", "other", "serial", "stale", "batch", "missing", "auth"} {
		t.Run(fault, func(t *testing.T) {
			c, a := sale(t), sampleAccess()
			j := Journal{t.TempDir()}
			raw, _ := json.Marshal(exchange{Serial: a.Serial, Commands: []Command{c}})
			cloud := NewCloud()
			p := &claimPeer{reply: fault}
			cloud.client.Transport = p.serve(t, a, transport(func(*http.Request) (*http.Response, error) { return response(200, string(raw)) }))
			r, status := cloud.step(t.Context(), a, j, []Reply{}, noDevice(t))
			if len(r) != 1 || r[0].Stop != "unresolved_document" || r[0].ID != c.ID || (status == 403) != (fault == "auth") {
				t.Fatal("unsafe receipt claim")
			}
			if saved := j.execute(t.Context(), a, resultOf(c), noDevice(t)); saved.Stop != "unresolved_document" {
				t.Fatal("lost intent")
			}
		})
	}
}
