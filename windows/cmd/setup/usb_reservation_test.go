package main

import (
	"context"
	"testing"
	"testing/synctest"
	"time"

	"github.com/annv1980/rosli-atol-agent/windows/internal/agent"
)

func TestDetectionReservesUSBOnlyAfterWorkerYields(t *testing.T) {
	for _, mode := range []string{"free", "warm", "printing", "changed", "cancelled", "lost lock"} {
		t.Run(mode, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				ctx, cancel := context.WithCancel(t.Context())
				defer cancel()
				start := time.Now()
				current := agent.Access{Serial: "123"}
				free, held, paused := mode == "free", false, false
				requests, probes := 0, 0
				reserve := func() func() {
					if !free || mode == "lost lock" {
						return nil
					}
					held = true
					return func() { held = false }
				}
				pause := func(take func()) {
					requests++
					if mode == "printing" {
						return
					}
					paused, free = true, true
					take()
					paused = false
					if mode == "cancelled" {
						cancel()
					}
				}
				load := func() (agent.Access, error) {
					if !held {
						t.Fatal("reading unprotected installation")
					}
					if mode == "changed" {
						return agent.Access{Serial: "456"}, nil
					}
					return current, nil
				}
				serial, reason := readExclusive(ctx, current, reserve, pause, load, func(string) (string, string) {
					probes++
					if !held || paused {
						t.Fatal("USB access without exclusive lock after service resumed")
					}
					return current.Serial, ""
				})
				if held || requests > 1 || (requests == 0) != (mode == "free") {
					t.Fatal("release or pause count")
				}
				switch mode {
				case "free", "warm":
					if probes != 1 || serial != current.Serial || reason != "" || !time.Now().Equal(start) {
						t.Fatal("detection failed or delayed")
					}
				default:
					if probes != 0 || serial != "" || reason == "" {
						t.Fatal("touched a busy, cancelled or different installation")
					}
					if (mode == "printing" || mode == "lost lock") && time.Since(start) != 15*time.Second {
						t.Fatal("unexpected work wait")
					}
				}
			})
		})
	}
}
