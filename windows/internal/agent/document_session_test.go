package agent

import (
	"context"
	"testing"
	"testing/synctest"
	"time"
)

type sessionRegister struct {
	*liveRegister
	base                     fakeDevice
	kind                     string
	changed                  bool
	opens, reads, idleChecks int
	called                   time.Time
}

func (d *sessionRegister) interrupted() bool { return false }

func (d *sessionRegister) receiptClosed() bool {
	d.idleChecks++
	return d.base.receiptClosed()
}

func (d *sessionRegister) call(task object, deadline *time.Time) (object, int) {
	if deadline == nil {
		d.reads++
		if task["type"] == "getShiftStatus" && d.kind == "openShift" {
			return object{"shiftStatus": object{"state": "closed", "number": float64(3)}}, 0
		}
		if task["type"] == "getFnStatus" {
			last := 9 + d.base.writes
			if d.changed {
				last++
			}
			return object{"fnStatus": object{"fiscalDocumentNumber": float64(last)}}, 0
		}
		return d.base.call(task, nil)
	}
	d.called = time.Now()
	if task["type"] != d.kind {
		return nil, -1
	}
	if d.kind == "sell" {
		result, code := d.base.call(task, deadline)
		if code == 0 {
			result["fiscalParams"].(object)["fiscalDocumentNumber"] = float64(9 + d.base.writes)
		}
		return result, code
	}
	d.base.writes++
	return object{"fiscalParams": object{
		"fnNumber": "1111111111111111", "registrationNumber": "2222222222222222",
		"fiscalDocumentNumber": float64(9 + d.base.writes),
	}}, 0
}

func (d *sessionRegister) pipe(t *testing.T, j Journal) DeviceCall {
	return testDriverPipe(t, j, func() printingDevice { d.opens++; return d })
}

func sessionCommands(t *testing.T, kind string) (Access, Command, Command) {
	t.Helper()
	a, doc := sampleAccess(), sale(t)
	if kind != "sell" {
		doc.Request.Tasks = []object{{"type": kind}}
	}
	state := Command{ID: a.Public, Device: a.Device, Action: "state", Expires: doc.Expires, DocumentID: doc.ID}
	return a, state, doc
}

func TestSingleSessionFromStateToOneDocument(t *testing.T) {
	for _, kind := range []string{"sell", "openShift", "closeShift"} {
		t.Run(kind, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				a, state, doc := sessionCommands(t, kind)
				j := Journal{t.TempDir()}
				d, peer := &sessionRegister{kind: kind}, &claimPeer{}
				start := time.Now()
				confirmed := func(r Reply) {
					if r.ID != doc.ID || r.Data["uuid"] != doc.ID {
						t.Fatal("document did not succeed")
					}
				}
				initial := func(r Reply) {
					confirmed(r)
					if !time.Now().Equal(d.called) {
						t.Fatal("confirmed document waited before delivery")
					}
				}
				replay := func(r Reply) {
					confirmed(r)
					if time.Since(d.called) != 750*time.Millisecond {
						t.Fatal("replayed journal answer escaped pacing")
					}
				}
				runWithPeer(t, a, j, d.pipe(t, j), peer, exchangeTurn{issue: &state},
					exchangeTurn{receive: func(r Reply) {
						if r.Data["deviceId"] != a.Device || !time.Now().Equal(start) {
							t.Fatal("state was incomplete or delayed")
						}
					}, issue: &doc}, exchangeTurn{receive: initial, issue: &doc}, exchangeTurn{receive: replay})
				wantClaims := 0
				if kind == "sell" {
					wantClaims = 1
				}
				if d.opens != 1 || d.base.writes != 1 || d.reads != 12 || d.idleChecks != 2 || !d.called.Equal(start) || peer.attempts != wantClaims {
					t.Fatalf("opens=%d writes=%d reads=%d checks=%d delay=%s claims=%d", d.opens, d.base.writes, d.reads, d.idleChecks, d.called.Sub(start), peer.attempts)
				}
			})
		})
	}
}

func TestSessionRechecksDeviceAndNeverRepeatsAnUncertainSale(t *testing.T) {
	for _, fault := range []string{"fd", "busy", "claim", "pipe", "timeout"} {
		t.Run(fault, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				a, state, doc := sessionCommands(t, "sell")
				j := Journal{t.TempDir()}
				d, peer := &sessionRegister{kind: "sell"}, &claimPeer{}
				invoke := d.pipe(t, j)
				var slot *childSlot
				usb := func(ctx context.Context, s string, c Command) Reply {
					slot = ctx.Value(childSlotKey{}).(*childSlot)
					return invoke(ctx, s, c)
				}
				interrupt := func(Reply) {
					if slot.prepared == nil {
						t.Fatal("no session")
					}
					switch fault {
					case "fd":
						d.changed = true
					case "busy":
						d.base.openReceipt = true
					case "claim":
						peer.reply = "lost"
					case "pipe":
						send := slot.exchange
						slot.exchange = func(w work) (childReply, bool) { send(w); return childReply{}, false }
					case "timeout":
						slot.rearm = func() bool { return false }
					}
				}
				rejected := func(r Reply) {
					if r.ID != doc.ID || r.Data["uuid"] == doc.ID || slot.exchange != nil {
						t.Fatal("false success or leaked child")
					}
				}
				runWithPeer(t, a, j, usb, peer, exchangeTurn{issue: &state}, exchangeTurn{receive: interrupt, issue: &doc},
					exchangeTurn{receive: rejected, issue: &doc}, exchangeTurn{receive: rejected})
				writes := 0
				if fault == "pipe" {
					writes = 1
				}
				if d.opens != 1 || d.base.writes != writes || peer.attempts != 1 {
					t.Fatalf("unexpected replay: %d %d %d", d.opens, d.base.writes, peer.attempts)
				}
			})
		})
	}
}

func TestStateDoesNotKeepPortWhenNoDocumentFollows(t *testing.T) {
	for _, fault := range []string{"idle", "blocked", "lost"} {
		t.Run(fault, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				a, state, _ := sessionCommands(t, "sell")
				j := Journal{t.TempDir()}
				d := &sessionRegister{kind: "sell"}
				d.base.openReceipt = fault == "blocked"
				invoke := d.pipe(t, j)
				var slot *childSlot
				usb := func(ctx context.Context, s string, c Command) Reply {
					slot = ctx.Value(childSlotKey{}).(*childSlot)
					return invoke(ctx, s, c)
				}
				start := time.Now()
				check := func(r Reply) {
					if r.ID != state.ID || fault == "blocked" && (slot.prepared != nil || time.Since(start) != 750*time.Millisecond) {
						t.Fatal("busy read retained or expedited")
					}
				}
				last := exchangeTurn{advance: func() {
					if slot.exchange != nil || d.base.writes != 0 {
						t.Fatal("driver retained across idle poll")
					}
				}}
				if fault == "lost" {
					last.receive = check
				}
				runSession(t, a, j, usb, exchangeTurn{issue: &state}, exchangeTurn{receive: check, lost: fault == "lost"}, last)
			})
		})
	}
}
