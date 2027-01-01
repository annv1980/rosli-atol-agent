package agent

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"testing"
	"testing/synctest"
	"time"
)

func TestDedicatedRegisterSharesOnlyTheDriver(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		j, a := Journal{t.TempDir()}, sampleAccess()
		d, peer := &sessionRegister{}, &claimPeer{}
		var turns []exchangeTurn
		for i, kind := range []string{"openShift", "sell", "sell", "closeShift"} {
			_, state, doc := sessionCommands(t, kind)
			state.ID = fmt.Sprintf("55555555-2222-4222-9222-%012d", i)
			doc.ID = fmt.Sprintf("66666666-2222-4222-9222-%012d", i)
			doc.Request.UUID, state.DocumentID = doc.ID, doc.ID
			*doc.Guard.FD = 9 + i
			var start time.Time
			turns = append(turns, exchangeTurn{issue: &state, advance: func() {
				d.kind = kind
				start = time.Now()
			}}, exchangeTurn{issue: &doc, receive: func(r Reply) {
				if r.ID != state.ID || r.Data["fnStatus"].(object)["fiscalDocumentNumber"] != float64(9+i) {
					t.Fatal("stale state")
				}
			}}, exchangeTurn{receive: func(r Reply) {
				if r.Data["uuid"] != doc.ID || d.base.writes != i+1 || !d.called.Equal(start) || !time.Now().Equal(d.called) {
					t.Fatal("missing or delayed document")
				}
			}})
			// More than the two minute per-command watchdog, with healthy polls.
			for n := 0; n < 65; n++ {
				turns = append(turns, exchangeTurn{})
			}
		}
		runWithPeer(t, a, j, d.pipe(t, j), peer, turns...)
		if d.opens != 1 || d.base.writes != 4 || d.reads != 48 || d.idleChecks != 8 || peer.attempts != 2 {
			t.Fatalf("opens=%d writes=%d reads=%d checks=%d claims=%d", d.opens, d.base.writes, d.reads, d.idleChecks, peer.attempts)
		}
	})
}

func TestStandbyReleasedAfterFailedExchange(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		a, state, doc := sessionCommands(t, "sell")
		j, d := Journal{t.TempDir()}, &sessionRegister{kind: "sell"}
		invoke := d.pipe(t, j)
		var slot *childSlot
		usb := func(ctx context.Context, s string, c Command) Reply {
			slot = ctx.Value(childSlotKey{}).(*childSlot)
			return invoke(ctx, s, c)
		}
		runSession(t, a, j, usb, exchangeTurn{issue: &state}, exchangeTurn{receive: func(Reply) {}, issue: &doc},
			exchangeTurn{receive: func(r Reply) {
				if slot.standby == nil || r.ID != doc.ID {
					t.Fatal("driver should be available")
				}
			}, lost: true},
			exchangeTurn{receive: func(r Reply) {
				if slot.exchange != nil || r.ID != doc.ID {
					t.Fatal("lost response retained USB or lost proof")
				}
			}})
		if d.base.writes != 1 {
			t.Fatal("retried the sale")
		}
	})
}

func TestNextQueuedDocumentDoesNotCreateAnUnboundedPollLoop(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		a, state, first := sessionCommands(t, "sell")
		_, next, second := sessionCommands(t, "sell")
		next.ID = "55555555-2222-4222-9222-555555555555"
		second.ID = "66666666-2222-4222-9222-666666666666"
		second.Request.UUID, next.DocumentID = second.ID, second.ID
		*second.Guard.FD = 10
		j, d := Journal{t.TempDir()}, &sessionRegister{kind: "sell"}
		start := time.Now()
		runSession(t, a, j, d.pipe(t, j),
			exchangeTurn{issue: &state},
			exchangeTurn{receive: func(Reply) {}, issue: &first},
			exchangeTurn{receive: func(r Reply) {
				if r.Data["uuid"] != first.ID || !time.Now().Equal(start) {
					t.Fatal("first answer was delayed")
				}
			}, issue: &next},
			exchangeTurn{receive: func(r Reply) {
				if r.ID != next.ID || time.Since(start) != 750*time.Millisecond {
					t.Fatal("consecutive documents bypassed pacing")
				}
			}, issue: &second},
			exchangeTurn{receive: func(r Reply) {
				if r.Data["uuid"] != second.ID || !time.Now().Equal(d.called) || d.opens != 1 || d.base.writes != 2 {
					t.Fatal("second answer not delivered on the same connection")
				}
			}},
		)
	})
}

func TestStandbyNeverAcceptsADocumentOrForeignRegister(t *testing.T) {
	a, state, doc := sessionCommands(t, "sell")
	s := &childSlot{standby: &a, exchange: func(work) (childReply, bool) {
		t.Fatal("sent invalid job to a parked driver")
		return childReply{}, false
	}}
	for _, w := range []work{{a.Serial, doc, nil}, {"123", state, nil}, {a.Serial, state, &intent{}}} {
		if _, ok := s.resume(w); ok {
			t.Fatal("unexpected reuse")
		}
	}
	state.Device = "other"
	if _, ok := s.resume(work{a.Serial, state, nil}); ok {
		t.Fatal("other binding")
	}
}

func TestOnlyOrdinaryDirectPollOffersSession(t *testing.T) {
	a := sampleAccess()
	for _, mode := range []string{"idle", "standby", "paper", "probe"} {
		slot := &childSlot{}
		if mode == "standby" || mode == "paper" {
			slot.exchange = func(work) (childReply, bool) { panic("unexpected job") }
		}
		if mode == "standby" {
			slot.standby = &a
		}
		c := NewCloud()
		c.client.Transport = transport(func(req *http.Request) (*http.Response, error) {
			var body object
			if json.NewDecoder(req.Body).Decode(&body) != nil || (body["service_single_session"] == true) != (mode == "idle" || mode == "standby") {
				t.Fatalf("wrong capability for %s", mode)
			}
			raw, _ := json.Marshal(exchange{Serial: a.Serial, Commands: []Command{}})
			return response(200, string(raw))
		})
		ctx := context.WithValue(t.Context(), childSlotKey{}, slot)
		if _, status := c.poll(ctx, a, mode == "probe", []Reply{}); status != 200 {
			t.Fatal("bad poll")
		}
	}
}

func TestDriverReleasedBeforeInstallerTakesOver(t *testing.T) {
	a := sampleAccess()
	activity := &activityModel{}
	activity.held.Store(true)
	closed, called := false, false
	slot := &childSlot{standby: &a, close: func() error { closed = true; return nil }}
	ctx := context.WithValue(t.Context(), childSlotKey{}, slot)
	controls := NewServiceControls()
	QueueIdle(controls.Idle, func(func()) {
		called = true
		if !closed || activity.held.Load() {
			t.Fatal("installer granted access while USB or parent lock still held")
		}
		activity.excluded.Store(true)
	})
	c := NewCloud()
	c.client.Transport = serviceTransport{
		requests: controls.Idle, endpoint: api + a.Public + "/exchange", activity: activity,
		next: transport(func(*http.Request) (*http.Response, error) {
			t.Fatal("polled while setup was reading the serial")
			return nil, errResponse
		}),
	}
	c.poll(ctx, a, false, []Reply{})
	if !called || !closed || slot.standby != nil {
		t.Fatal("control ignored")
	}
}

func TestPairedDocumentPreservesOnlyOriginalPaperWatch(t *testing.T) {
	for _, kind := range []string{"sell", "openShift", "closeShift"} {
		t.Run(kind, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				a, state, doc := sessionCommands(t, kind)
				j := Journal{t.TempDir()}
				d := newLiveRegister(t, &doc, j, kind, "replace")
				opens := 0
				invoke := testDriverPipe(t, j, func() printingDevice { opens++; return d })
				runSession(t, a, j, invoke,
					exchangeTurn{issue: &state},
					exchangeTurn{receive: func(r Reply) {
						if r.ID != state.ID || r.Error != "" {
							t.Fatal("state failed")
						}
					}, issue: &doc},
					exchangeTurn{receive: func(r Reply) {
						if r.Data["uuid"] != doc.ID || r.isPrintNotice() {
							t.Fatal("wrong original")
						}
					}},
					exchangeTurn{advance: func() { d.state.Paper, d.state.Ready = true, true }},
					exchangeTurn{receive: func(r Reply) {
						if !r.isPrintNotice() || r.ID != doc.ID {
							t.Fatal("wrong continuation")
						}
					}},
				)
				if opens != 1 || d.calls != 1 {
					t.Fatalf("opens=%d continuations=%d", opens, d.calls)
				}
			})
		})
	}
}

func TestWatchdogCannotReviveAnExpiredUSBChild(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		expired := make(chan struct{})
		slot := &childSlot{}
		timer := slot.watchdog(func() { close(expired) })
		defer timer.Stop()
		time.Sleep(110 * time.Second)
		if !slot.renew() {
			t.Fatal("live worker timed out")
		}
		time.Sleep(20 * time.Second)
		synctest.Wait()
		select {
		case <-expired:
			t.Fatal("healthy poll did not extend the worker lifetime")
		default:
		}
		time.Sleep(101 * time.Second)
		synctest.Wait()
		select {
		case <-expired:
		default:
			t.Fatal("expired worker still running")
		}
		if slot.renew() {
			t.Fatal("worker resumed after missing the watchdog deadline")
		}
	})
}
