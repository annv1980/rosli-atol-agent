package agent

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"testing"
	"testing/synctest"
	"time"
)

// Each session is a fresh service process on the same journal. The peer
// authenticates the binding before offering one command per normal poll.
type exchangeTurn struct {
	wake    *bool
	sample  func(*printProgress)
	advance func()
	receive func(Reply)
	notice  func(Reply)
	issue   *Command
	stopAck string
	lost    bool
}

func runSession(t *testing.T, a Access, j Journal, invoke DeviceCall, turns ...exchangeTurn) {
	t.Helper()
	runWithPeer(t, a, j, invoke, &claimPeer{}, turns...)
}
func runWithPeer(t *testing.T, a Access, j Journal, invoke DeviceCall, peer *claimPeer, turns ...exchangeTurn) {
	t.Helper()
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	cloud := NewCloud()
	cloud.client.Timeout = 0
	probe := true
	cloud.client.Transport = transport(func(req *http.Request) (*http.Response, error) {
		var body struct {
			Token   string
			Serial  string `json:"service_serial"`
			Probe   bool   `json:"service_probe"`
			Wait    bool   `json:"service_wait"`
			Results []Reply
			Sample  *printProgress `json:"service_print_progress"`
		}
		if req.URL.String() != api+a.Public+"/exchange" || json.NewDecoder(req.Body).Decode(&body) != nil || body.Token != a.Token || body.Serial != a.Serial || body.Probe != probe || body.Results == nil {
			t.Fatal("wrong session or request")
		}
		batch := exchange{Serial: a.Serial, Commands: []Command{}}
		if probe {
			if len(body.Results) != 0 || body.Sample != nil || body.Wait {
				t.Fatal("work before authorization")
			}
			probe = false
		} else {
			if len(turns) == 0 {
				t.Fatal("unexpected extra poll")
			}
			turn := turns[0]
			turns = turns[1:]
			if turn.wake != nil && !body.Wait || body.Wait && (len(body.Results) != 0 || body.Sample != nil || pollKind(req) != idlePoll) {
				t.Fatal("wrong wait capability")
			}
			batch.Wake = turn.wake
			if turn.sample != nil {
				turn.sample(body.Sample)
			}
			if turn.notice != nil {
				if len(body.Results) != 2 || !body.Results[1].isPrintNotice() {
					t.Fatal("state missing the original print confirmation")
				}
				turn.notice(body.Results[1])
				body.Results = body.Results[:1]
			}
			if turn.receive != nil {
				if len(body.Results) != 1 {
					t.Fatal("missing reply")
				}
				turn.receive(body.Results[0])
			} else if len(body.Results) != 0 {
				t.Fatal("unexpected reply")
			}
			if turn.advance != nil {
				turn.advance()
			}
			if turn.issue != nil {
				batch.Commands = []Command{*turn.issue}
			}
			batch.StopAck = turn.stopAck
			if len(turns) == 0 {
				cancel()
			}
			if turn.lost {
				return nil, io.ErrUnexpectedEOF
			}
		}
		raw, err := json.Marshal(batch)
		if err != nil {
			t.Fatal(err)
		}
		return response(200, string(raw))
	})
	cloud.client.Transport = peer.serve(t, a, cloud.client.Transport)
	cloud.Run(ctx, a, j, invoke, func() (Access, error) { return a, nil })
	if probe || len(turns) != 0 {
		t.Fatal("incomplete exchange")
	}
}

// Model the changing FN counter and a second receipt with the same amount.
type successiveSales struct {
	fakeDevice
	last int
}

func (d *successiveSales) call(q object, deadline *time.Time) (object, int) {
	v, code := d.fakeDevice.call(q, deadline)
	if q["type"] == "getFnStatus" {
		v["fnStatus"].(object)["fiscalDocumentNumber"] = float64(d.last)
	}
	if deadline != nil && code == 0 {
		d.last++
		v["fiscalParams"].(object)["fiscalDocumentNumber"] = float64(d.last)
	}
	return v, code
}

func TestRunRecoversOnlyOriginalReceiptWhileIndependentSaleFinishes(t *testing.T) {
	for _, kind := range []string{"sell", "sellReturn"} {
		for _, fault := range []string{"exact", "no_fd", "newer_fd", "other_guid", "both_foreign", "missing_journal", "199", "bad_child"} {
			t.Run(kind+"/"+fault, func(t *testing.T) {
				synctest.Test(t, func(t *testing.T) {
					a := sampleAccess()
					j := Journal{t.TempDir()}
					first, next := sale(t), sale(t)
					first.Request.Tasks[0]["type"] = kind
					next.ID, next.Request.UUID = a.ID, a.ID
					original := resultOf(first)
					evidence := specimen(first.ID, kind == "sellReturn")
					d := &successiveSales{last: 9}
					issued, reads := 0, 0
					invoke := func(_ context.Context, s string, cmd Command) Reply {
						switch cmd.Action {
						case "submit":
							if cmd.ID == first.ID {
								issued++
								if fault != "no_fd" {
									d.last++
								}
								return unknown(first.ID)
							}
							if cmd.ID != next.ID {
								t.Fatal("unrelated sale")
							}
							return perform(d, s, cmd)
						case "recover":
							reads++
							if cmd.ID != first.ID || cmd.Request != nil || cmd.check == nil {
								t.Fatal("unrelated recovery")
							}
							if fault == "bad_child" {
								return Reply{ID: cmd.ID, Data: object{"uuid": cmd.ID}}
							}
							return inspectReceipt(evidence, s, cmd, *cmd.check)
						}
						t.Fatal("unexpected USB action")
						return Reply{}
					}
					stop := func(r Reply) {
						if r.ID != first.ID || r.Stop != "unresolved_document" || r.Data != nil {
							t.Fatal("missing stop")
						}
					}
					runSession(t, a, j, invoke, exchangeTurn{issue: &first}, exchangeTurn{receive: stop, lost: true})
					switch fault {
					case "no_fd":
						evidence.p.FD--
						evidence.fd = 0
					case "newer_fd":
						d.last++
						evidence.p.FD++
					case "both_foreign":
						evidence.foreignEcho(t, next.ID)
					case "other_guid":
						evidence.guid = next.ID
					case "missing_journal":
						evidence.ej = nil
					case "199":
						evidence.code = 199
					}
					*next.Guard.FD = d.last
					var accepted string
					check := stop
					ack := first.ID
					if fault == "exact" {
						ack = ""
						check = func(r Reply) {
							i, ok := readIntent(j.Dir+"/"+first.ID, a.Public+"/"+a.Serial+"/"+a.Device, first.ID)
							if !ok || !verifiedRecovery(r, sampleAccess().Serial, i) || accepted != "" && accepted != fingerprint(r) {
								t.Fatal("unproven or changed receipt")
							}
							accepted = fingerprint(r)
						}
					}
					runSession(t, a, Journal{j.Dir}, invoke, exchangeTurn{issue: &original}, exchangeTurn{receive: check, lost: true}, exchangeTurn{receive: check, stopAck: ack}, exchangeTurn{issue: &next}, exchangeTurn{receive: func(r Reply) {
						if r.ID != next.ID || r.Data["uuid"] != next.ID || r.Stop != "" {
							t.Fatal("B not delivered")
						}
					}})
					if issued != 1 || d.writes != 1 || reads != 1 {
						t.Fatal("duplicate submission or recovery during redelivery")
					}
					evidence.guid = next.ID
					evidence.p.FD = d.last
					runSession(t, a, Journal{j.Dir}, invoke, exchangeTurn{issue: &original}, exchangeTurn{receive: check, stopAck: ack})
					if issued != 1 || d.writes != 1 || fault == "exact" && reads != 1 || fault != "exact" && reads != 2 {
						t.Fatal("wrong recovery after restarting")
					}
				})
			})
		}
	}
}

func TestRunReadsEarlierReceiptOnlyAfterSameTotalSale(t *testing.T) {
	for _, kind := range []string{"sell", "sellReturn"} {
		for _, fault := range []string{"exact", "date", "absent", "foreign", "shift", "moving", "amount", "different_fd", "marker"} {
			t.Run(kind+"/"+fault, func(t *testing.T) {
				synctest.Test(t, func(t *testing.T) {
					a, j := sampleAccess(), Journal{t.TempDir()}
					first, next := sale(t), sale(t)
					first.Request.Tasks[0]["type"] = kind
					next.ID, next.Request.UUID = a.ID, a.ID
					*next.Guard.FD = 10
					d := &successiveSales{last: 9}
					e := specimen(first.ID, kind == "sellReturn")
					e.documentDate = e.fn["1012"].(string)
					e.ej = nil // Last-document TLVs now belong to B.
					reads, calls := 0, 0
					invoke := func(_ context.Context, s string, c Command) Reply {
						switch {
						case c.Action == "submit" && c.ID == first.ID:
							calls++
							d.last++
							return unknown(c.ID)
						case c.Action == "submit" && c.ID == next.ID:
							return perform(d, s, c)
						case c.Action == "recover" && c.ID == first.ID && c.Request == nil:
							reads++
							if d.last != 11 || c.check == nil {
								t.Fatal("read before B")
							}
							return inspectReceipt(e, s, c, *c.check)
						default:
							t.Fatal("unexpected device call")
							return Reply{}
						}
					}
					stop := func(r Reply) {
						if r.ID != first.ID || r.Stop != "unresolved_document" || r.Data != nil {
							t.Fatal("false proof")
						}
					}
					runSession(t, a, j, invoke, exchangeTurn{issue: &first}, exchangeTurn{receive: stop, lost: true})
					runSession(t, a, j, invoke, exchangeTurn{issue: &next}, exchangeTurn{receive: func(r Reply) {
						if r.Data["uuid"] != next.ID || d.last != 11 {
							t.Fatal("missing B")
						}
					}})
					e.p.FD = d.last
					i, ok := readIntent(j.Dir+"/"+first.ID, a.Public+"/"+a.Serial+"/"+a.Device, first.ID)
					if !ok {
						t.Fatal("missing intent")
					}
					if _, ok := verifyOriginal(e, a.Serial, i); ok {
						t.Fatal("historical FD authorized printing")
					}
					e.reads = 0
					switch fault {
					case "date":
						e.documentDate = "2026-12-27T15:11:01+03:00"
					case "absent":
						e.documentDate = ""
					case "foreign":
						e.foreignEcho(t, next.ID)
					case "shift":
						e.p.Shift++
					case "moving":
						e.move = true
					case "amount":
						e.fn["1020"] = 13.0
					case "different_fd":
						e.fd = 9
						e.fn["1040"] = 9.0
					case "marker":
						e.fn["1084"] = object{"1085": "Росли", "1086": next.ID}
					}
					original := resultOf(first)
					check, ack := stop, first.ID
					if fault == "exact" {
						ack = ""
						check = func(r Reply) {
							p, valid := receiptProof(r, a.Serial, i, true)
							if !valid || p.Position.FD != 10 || p.Kind != kind || p.Total != 12.5 || r.ID != first.ID {
								t.Fatal("wrong original")
							}
						}
					}
					runSession(t, a, j, invoke, exchangeTurn{issue: &original}, exchangeTurn{receive: check, lost: true}, exchangeTurn{receive: check, stopAck: ack})
					if fault == "exact" {
						runSession(t, a, j, noDevice(t), exchangeTurn{issue: &original}, exchangeTurn{receive: check})
					}
					if calls != 1 || d.writes != 1 || d.last != 11 || reads != 1 {
						t.Fatal("duplicate or missing operation")
					}
				})
			})
		}
	}
}
