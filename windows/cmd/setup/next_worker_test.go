package main

import (
	"context"
	"os"
	"strings"
	"testing"
	"testing/synctest"

	"github.com/annv1980/rosli-atol-agent/windows/internal/agent"
)

func TestRestartWaitsPastStaleSCMStatusAndStartsAtMostOnce(t *testing.T) {
	for _, mode := range []string{"normal", "already requested", "SCM", "old PID still reported", "start failed", "invalid"} {
		t.Run(mode, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				startCalls, queries := 0, 0
				pid, err := awaitWorker(t.Context(), 51, mode == "already requested", func() (workerState, uint32, error) {
					queries++
					if mode == "invalid" {
						return 0, 0, queryUnknown
					}
					if queries == 1 || mode == "old PID still reported" {
						return workerRunning, 51, nil
					}
					if queries < 5 && mode != "SCM" {
						return workerStopped, 0, nil
					}
					if queries <= 6 {
						return workerChanging, 0, nil
					}
					return workerRunning, 52, nil
				}, func() error {
					startCalls++
					if mode == "start failed" {
						return startUnknown
					}
					return nil
				})
				if (mode == "normal" || mode == "already requested" || mode == "SCM") != (err == nil && pid == 52) {
					t.Fatal(pid, err)
				}
				if startCalls > 1 || (startCalls == 1) != (mode == "normal" || mode == "start failed") {
					t.Fatal(startCalls)
				}
			})
		})
	}
}

func TestRestartAfterInterruptedHelperBeforeExit(t *testing.T) {
	pc := newFrozenPC(t, "alive with request")
	r := agent.RestartRequest{ID: grantID, Device: pc.a.Device, Serial: pc.a.Serial, Public: pc.a.Public, PID: pc.pid, Created: 510}
	if !r.Store(pc.dir, pc.a) || r.Store(pc.dir, pc.a) {
		t.Fatal("request ownership")
	}
	pc.awake = true
	if err := pc.handle(); err != nil || pc.prompts != 0 || pc.stops != 0 || pc.starts != 0 || pc.reads != 1 || pc.last != reconnectAccepted {
		t.Fatal(pc, err)
	}
	if _, err := agent.LoadRestart(pc.dir, pc.a); !os.IsNotExist(err) {
		t.Fatal("did not release on fresh answer")
	}
}

func TestRestartMarkerIsNeverIgnoredByRollbackOrUpdate(t *testing.T) {
	dir, _, next := seededService(t)
	a, target := replacementAccess()
	r := agent.RestartRequest{ID: grantID, Device: a.Device, Serial: a.Serial, Public: a.Public, PID: 51, Created: 510}
	if !r.Store(dir, a) {
		t.Fatal("marker not persisted")
	}
	f := versionChange{dir: dir, image: next, version: "1.0.2", current: func() (serviceInstance, error) { return serviceInstance{access: a}, nil }}
	if _, err := f.run(context.Background(), grantID, grantSecret, target); err != changeBusy {
		t.Fatal(err)
	}
}

func TestRestartDialogsKeepOneExplicitAction(t *testing.T) {
	serial := strings.Repeat("3", 30)
	for _, p := range []setupPage{restartPrompt(serial), restartWait, restartReady(serial), restartUnconfirmed.page, restartDisputed, restartBusy.page} {
		items := p.layout(agent.Version, func(pt int, s string) int { return (pt*7*len([]rune(s)) + 9) / 10 })
		count := 0
		for i, c := range items {
			if c.Role == accept && p.Action != "" {
				count++
			}
			if c.X < 0 || c.Y < 0 || c.X+c.W > panelWidth || c.Y+c.H > panelHeight || c.Role == label && c.X == 160 && (c.Y < 40 || c.Y+c.H > 238) {
				t.Fatal(p.Title, c)
			}
			if selected(items, 2, uintptr(firstControl+i)) != dismiss {
				t.Fatal("escape confirms")
			}
		}
		if count > 1 || (count == 1) != (p == restartPrompt(serial)) || selected(items, 1, 0) == accept {
			t.Fatal(p.Title, count)
		}
	}
}
