package main

import (
	"context"
	"strings"
	"testing"

	"github.com/annv1980/rosli-atol-agent/windows/internal/agent"
)

func TestUpdateAndRollbackRequireTheSameIdleInstallation(t *testing.T) {
	for _, mode := range []string{"running", "stopped", "hung", "cancel", "busy", "busy later", "access revoked", "new pid", "unknown journal", "missing ack", "still running", "restart failed", "other device", "server mismatch", "rollback"} {
		t.Run(mode, func(t *testing.T) {
			dir, old, next := seededService(t)
			if mode == "rollback" {
				p, e := planVersion(dir, "1.0.2", next)
				if e != nil || p.apply(dir, next) != nil {
					t.Fatal("fixture")
				}
			}
			busy := mode == "busy"
			a := agent.Access{ID: grantID, Secret: grantSecret, Token: strings.Repeat("a", 64), Serial: serialNumber, Device: "rosli", Public: grantID}
			target := agent.SetupTarget{Target: agent.Target{Restore: true, Serial: serialNumber, Device: a.Device, Public: grantID}, ChangeVersion: true, WorkPending: &busy, ReceiptContract: agent.ReceiptContract}
			if mode == "server mismatch" {
				target.ReceiptContract = "claim"
			}
			if mode == "other device" {
				target.Device = "another"
			}
			pid := uint32(77)
			if mode == "stopped" {
				pid = 0
			}
			confirms, permits, finish, starts := 0, 0, 0, 0
			v := versionChange{
				dir: dir, image: next, version: "1.0.2",
				current: func() (serviceInstance, error) { return serviceInstance{a, pid}, nil },
				ready: func(_ agent.Access) bool {
					return mode != "unknown journal" && !(mode == "busy later" && confirms != 0)
				},
				confirm: func(serial string, p versionPlan) bool {
					confirms++
					if mode == "new pid" {
						pid++
					}
					return mode != "cancel" && serial == serialNumber && (mode == "rollback") == p.rollback
				},
				authorize: func(_ context.Context, id, secret string, saved agent.Access) bool {
					permits++
					return mode != "access revoked" && id == grantID && secret == grantSecret && saved == a
				},
				finishIdle: func(p uint32, allow func() bool) bool {
					if p != pid || mode == "hung" || !allow() {
						return false
					}
					finish++
					if mode != "still running" {
						pid = 0
					}
					return mode != "missing ack"
				},
				start: func() error {
					starts++
					if pid != 0 {
						t.Fatal("second worker")
					}
					if mode == "restart failed" {
						return changeUnknown
					}
					pid = 88
					return nil
				},
			}
			actual, err := v.run(context.Background(), grantID, grantSecret, target)
			ok := mode == "running" || mode == "stopped" || mode == "rollback"
			if (err == nil) != ok || (actual != "") != ok || permits > 1 || finish > 1 || starts > 1 {
				t.Fatal(mode, err, actual, permits, finish, starts)
			}
			if (starts == 1) != (mode == "running" || mode == "restart failed" || mode == "rollback") {
				t.Fatal("unexpected startup")
			}
			if !ok && mode != "missing ack" && mode != "still running" && mode != "restart failed" && finish != 0 {
				t.Fatal("interrupted service")
			}
			wanted := old
			if mode == "running" || mode == "stopped" || mode == "restart failed" {
				wanted = next
			}
			_, data, e := installed(dir)
			if e != nil || string(data) != string(wanted) {
				t.Fatal("unexpected image")
			}
		})
	}
}

func TestStagingBindingSurvivesUpgradeAndRollback(t *testing.T) {
	dir, _, next := seededVersion(t, "1.0.3")
	a := agent.Access{ID: grantID, Secret: grantSecret, Token: strings.Repeat("a", 64), Serial: serialNumber, Device: "rosli", Public: grantID}
	state, _, err := installed(dir)
	if err != nil || agent.Environment() != "staging" {
		t.Fatal("fixture")
	}
	state.ServerProof = agent.ServerProof(a)
	if saveVersions(dir, state) != nil {
		t.Fatal("version record")
	}
	target := agent.Target{Restore: true, Serial: a.Serial, Device: a.Device, Public: a.Public}
	pid := uint32(9)
	flow := versionChange{
		dir: dir, image: next, version: agent.Version,
		current: func() (serviceInstance, error) {
			if !agent.LoadEnvironment(dir, a) {
				return serviceInstance{}, conflict
			}
			return serviceInstance{a, pid}, nil
		},
		ready:     func(agent.Access) bool { return true },
		confirm:   func(string, versionPlan) bool { return true },
		authorize: func(context.Context, string, string, agent.Access) bool { return true },
		finishIdle: func(p uint32, allow func() bool) bool {
			if pid == 0 || p != pid || !allow() {
				return false
			}
			pid = 0
			return true
		},
		start: func() error { pid = 10; return nil },
	}
	for _, want := range []string{agent.Version, "1.0.3"} {
		version, err := flow.replace(t.Context(), grantID, grantSecret, target)
		after, _, readErr := installed(dir)
		if version != want || err != nil || readErr != nil || after.Active.Version != want ||
			after.ServerProof != state.ServerProof || !agent.LoadEnvironment(dir, a) {
			t.Fatal("lost staging binding", want, err)
		}
	}
}
