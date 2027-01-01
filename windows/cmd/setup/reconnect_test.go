package main

import (
	"context"
	"github.com/annv1980/rosli-atol-agent/windows/internal/agent"
	"strings"
	"testing"
)

func TestReconnectUsesOneSpecificIdleProcess(t *testing.T) {
	for _, mode := range []string{"ok", "busy", "hung", "no permission", "wrong serial", "callback lost", "cancel", "pid changed", "rebound"} {
		t.Run(mode, func(t *testing.T) {
			saved := agent.Access{ID: grantID, Secret: grantSecret, Token: strings.Repeat("a", 64), Serial: serialNumber, Device: "rosli", Public: grantID}
			target := agent.Target{Restore: true, Serial: serialNumber, Device: "rosli", Public: grantID}
			if mode == "wrong serial" {
				target.Serial = "987"
			}
			attempts, approved, confirmed, checked := 0, 0, 0, 0
			r := reconnect{
				current: func() (agent.Access, uint32, error) {
					checked++
					if mode == "pid changed" && checked > 1 {
						return saved, 177, nil
					}
					if mode == "rebound" && checked > 2 {
						saved.Token = strings.Repeat("b", 64)
					}
					return saved, 122, nil
				},
				ask: func(pid uint32, apply bool) bool {
					if pid != 122 {
						t.Fatal("wrong process")
					}
					if apply {
						attempts++
						return mode != "callback lost"
					}
					return mode != "busy" && mode != "hung"
				},
				confirm: func(serial string) bool { confirmed++; return mode != "cancel" && serial == serialNumber },
				authorize: func(_ context.Context, id, secret string, _ agent.Access) bool {
					approved++
					return mode != "no permission" && id == grantID && secret == grantSecret
				},
			}
			err := r.run(context.Background(), grantID, grantSecret, target)
			if (err == nil) != (mode == "ok") || attempts > 1 || approved > 1 || confirmed > 1 || (attempts == 1) != (mode == "ok" || mode == "callback lost") {
				t.Fatalf("err %v, attempts %d", err, attempts)
			}
			if (mode == "busy" || mode == "hung" || mode == "wrong serial") && (confirmed != 0 || approved != 0) {
				t.Fatal("unconfirmed service")
			}
		})
	}
}
