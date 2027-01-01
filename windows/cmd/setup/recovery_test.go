package main

import (
	"context"
	"errors"
	"strings"
	"testing"

	"github.com/annv1980/rosli-atol-agent/windows/internal/agent"
)

func TestRecoveryNeverInstallsOrRebinds(t *testing.T) {
	for _, scenario := range []string{"stopped", "running", "foreign", "cancel", "updated", "wrong USB", "access changed", "already started", "start unknown"} {
		t.Run(scenario, func(t *testing.T) {
			target := agent.Target{Restore: true, Public: "22222222-2222-4222-9222-555555555555", Serial: serialNumber, Device: "rosli"}
			local := agent.Access{Public: target.Public, Serial: target.Serial, Device: target.Device, Token: strings.Repeat("c", 64), Secret: strings.Repeat("b", 64), ID: target.Public}
			f := &setupFixture{T: t, target: target}
			flow := f.flow()
			loads, consents, usb, requests, starts := 0, 0, 0, 0, 0
			r := recovery{
				loadStopped: func() (agent.Access, error) {
					loads++
					current := local
					switch {
					case scenario == "running" || (scenario == "already started" && loads == 3):
						return agent.Access{}, stoppedOnly
					case scenario == "foreign":
						current.Device = "another"
					case scenario == "updated" && loads == 2:
						current.Token = strings.Repeat("e", 64)
					}
					return current, nil
				},
				confirm: func(serial string) bool { consents++; return scenario != "cancel" && serial == target.Serial },
				identify: func(expected string) (string, string) {
					usb++
					if expected != target.Serial || scenario == "wrong USB" {
						return "111", ""
					}
					return expected, ""
				},
				authorize: func(_ context.Context, id, secret string, current agent.Access) bool {
					requests++
					return current == local && id == grantID && secret == grantSecret && scenario != "access changed"
				},
				start: func() error {
					starts++
					if scenario == "start unknown" {
						return errors.New("no reply")
					}
					return nil
				},
			}
			flow.manageService = func(ctx context.Context, id, secret string, target agent.SetupTarget) (setupPage, error) {
				return requestSent, r.run(ctx, id, secret, target.Target)
			}
			err := flow.run(context.Background(), grantID, grantSecret)
			if strings.Join(f.trace, ",") != "read" || (err == nil) != (scenario == "stopped" || scenario == "cancel") || starts > 1 ||
				(starts == 1) != (scenario == "stopped" || scenario == "start unknown") || requests > 1 || usb > 1 || consents > 1 {
				t.Fatalf("trace %v, starts %d, requests %d, USB %d, consent %d, err %v", f.trace, starts, requests, usb, consents, err)
			}
			if starts == 1 && (loads != 3 || usb != 1 || requests != 1 || consents != 1) {
				t.Fatal("unverified start")
			}
			if scenario == "cancel" && (usb != 0 || requests != 0) {
				t.Fatal("cancel still used device or consumed grant")
			}
			if (scenario == "running" || scenario == "foreign") && (usb != 0 || consents != 0 || requests != 0) {
				t.Fatal("wrong installation")
			}
		})
	}
}
