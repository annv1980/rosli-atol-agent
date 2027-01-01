package agent

import (
	"context"
	"encoding/json"
	"net/http"
	"testing"
	"testing/synctest"
	"time"
)

func TestWakeFetchesANewAuthenticatedCommandBeforeUSB(t *testing.T) {
	for _, kind := range []string{"openShift", "sell", "closeShift"} {
		t.Run(kind, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				a, state, doc := sessionCommands(t, kind)
				j, d := Journal{t.TempDir()}, &sessionRegister{kind: kind}
				start := time.Now()
				wake := true
				runSession(t, a, j, d.pipe(t, j),
					exchangeTurn{wake: &wake, advance: func() { time.Sleep(100 * time.Millisecond) }},
					exchangeTurn{issue: &state, advance: func() {
						if time.Since(start) != 100*time.Millisecond || d.opens != 0 {
							t.Fatal("wake delayed or touched USB")
						}
					}},
					exchangeTurn{receive: func(Reply) {}, issue: &doc},
					exchangeTurn{receive: func(r Reply) {
						if r.Data["uuid"] != doc.ID || d.base.writes != 1 || time.Since(start) != 100*time.Millisecond {
							t.Fatal("incorrect or delayed document")
						}
					}},
					exchangeTurn{wake: &wake, advance: func() {
						if time.Since(start) != 100*time.Millisecond {
							t.Fatal("idle poll not rearmed")
						}
					}},
				)
			})
		})
	}
}

func TestWaitTimeoutOldServerAndRepeatedWakePacing(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		a := sampleAccess()
		yes, no := true, false
		start := time.Now()
		at := func(ms int) func() {
			return func() {
				if time.Since(start) != time.Duration(ms)*time.Millisecond {
					t.Fatalf("expected %d ms, got %s", ms, time.Since(start))
				}
			}
		}
		runSession(t, a, Journal{t.TempDir()}, nil,
			exchangeTurn{wake: &no, advance: func() { time.Sleep(1500 * time.Millisecond) }},
			exchangeTurn{wake: &yes, advance: at(1500)},
			exchangeTurn{wake: &yes, advance: at(1500)},
			exchangeTurn{wake: &no, advance: at(3000)},
			exchangeTurn{advance: at(4500)},
			exchangeTurn{advance: at(6500), lost: true},
			exchangeTurn{advance: at(8500)},
		)
	})
}

func TestWakeIsOnlyAnEmptyIdleResponse(t *testing.T) {
	a, state, _ := sessionCommands(t, "sell")
	for _, mode := range []string{"probe", "mixed", "unrequested", "answer", "wrong_serial", "stop", "paper"} {
		t.Run(mode, func(t *testing.T) {
			slot := &childSlot{}
			if mode == "paper" {
				slot.exchange = func(work) (childReply, bool) { panic("unexpected job") }
			}
			ctx := context.WithValue(t.Context(), childSlotKey{}, slot)
			w := &commandWait{}
			if mode != "unrequested" {
				ctx = context.WithValue(ctx, commandWaitKey{}, w)
			}
			c := NewCloud()
			c.client.Transport = transport(func(req *http.Request) (*http.Response, error) {
				wake := true
				r := exchange{Serial: a.Serial, Commands: []Command{}, Wake: &wake}
				switch mode {
				case "mixed":
					r.Commands = []Command{state}
				case "wrong_serial":
					r.Serial = "333"
				case "stop":
					r.StopAck = state.ID
				}
				raw, _ := json.Marshal(r)
				return response(200, string(raw))
			})
			answers := []Reply{}
			if mode == "answer" {
				answers = append(answers, Reply{ID: state.ID})
			}
			if _, status := c.poll(ctx, a, mode == "probe", answers); status != 0 || w.wake != nil {
				t.Fatal("unexpected wake accepted")
			}
		})
	}
}

func TestIdlePollAcceptsFirstStateWithoutAnExtraWake(t *testing.T) {
	a, state, _ := sessionCommands(t, "sell")
	wait := &commandWait{}
	ctx := context.WithValue(t.Context(), childSlotKey{}, &childSlot{})
	ctx = context.WithValue(ctx, commandWaitKey{}, wait)
	cloud := NewCloud()
	requests := 0
	cloud.client.Transport = transport(func(req *http.Request) (*http.Response, error) {
		requests++
		var body object
		if json.NewDecoder(req.Body).Decode(&body) != nil || body["service_wait"] != true ||
			body["service_single_session"] != true || body["token"] != a.Token || body["service_serial"] != a.Serial {
			t.Fatal("expected an authenticated waiting poll")
		}
		raw, err := json.Marshal(exchange{Serial: a.Serial, Commands: []Command{state}})
		if err != nil {
			t.Fatal(err)
		}
		return response(http.StatusOK, string(raw))
	})
	got, status := cloud.poll(ctx, a, false, []Reply{})
	if status != http.StatusOK || wait.wake != nil || requests != 1 || len(got.Commands) != 1 ||
		got.Commands[0].ID != state.ID || got.Commands[0].Action != "state" || !got.Commands[0].validate(a) {
		t.Fatal("waiting poll did not directly deliver the first read")
	}
}
