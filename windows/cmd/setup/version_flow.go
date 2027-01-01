package main

import (
	"context"
	"os"

	"github.com/annv1980/rosli-atol-agent/windows/internal/agent"
)

type serviceInstance struct {
	access agent.Access
	pid    uint32 // zero only for a confirmed Stopped state
}
type versionChange struct {
	dir        string
	version    string
	image      []byte
	current    func() (serviceInstance, error)
	ready      func(agent.Access) bool
	confirm    func(string, versionPlan) bool
	authorize  func(context.Context, string, string, agent.Access) bool
	finishIdle func(uint32, func() bool) bool
	start      func() error
}

func (v versionChange) run(ctx context.Context, id, secret string, target agent.SetupTarget) (string, error) {
	if !target.ChangeVersion || !target.Restore {
		return "", foreignService
	}
	if target.ReceiptContract != agent.ReceiptContract {
		return "", incompatibleVersion
	}
	if target.WorkPending == nil || *target.WorkPending {
		return "", changeBusy
	}
	return v.replace(ctx, id, secret, target.Target)
}

func (v versionChange) replace(ctx context.Context, id, secret string, target agent.Target) (string, error) {
	saved, err := v.current()
	a := saved.access
	if err != nil || !a.Valid() || a.Public != target.Public || a.Serial != target.Serial || a.Device != target.Device {
		return "", foreignService
	}
	if _, err := agent.LoadRestart(v.dir, a); !os.IsNotExist(err) {
		return "", changeBusy
	}
	plan, err := planVersion(v.dir, v.version, v.image)
	if err != nil {
		return "", err
	}
	if ctx.Err() != nil || !v.ready(a) {
		return "", changeBusy
	}
	if !v.confirm(a.Serial, plan) {
		return "", cancelled
	}
	same := func(pid uint32) bool {
		current, e := v.current()
		return e == nil && current.access == a && current.pid == pid && ctx.Err() == nil
	}
	approved := false
	allow := func() bool {
		if approved || !same(saved.pid) || !v.ready(a) {
			return false
		}
		current, e := planVersion(v.dir, v.version, v.image)
		if e != nil || current != plan || !v.authorize(ctx, id, secret, a) {
			return false
		}
		approved = true
		return same(saved.pid)
	}
	if saved.pid == 0 {
		if !allow() {
			return "", noGrant
		}
	} else if !v.finishIdle(saved.pid, allow) || !approved {
		if approved {
			return "", changeUnknown
		}
		return "", changeBusy
	}
	// No fallback to a stop command, task termination or a second instance.
	if !same(0) || !v.ready(a) {
		return "", changeUnknown
	}
	// Older installers reject extra fields in their version record.
	if !earlier(plan.next.Version, "1.0.3") {
		plan.serverProof = agent.ServerProof(a)
	}
	if err = plan.apply(v.dir, v.image); err != nil {
		return "", changeUnknown
	}
	if !same(0) {
		return "", changeUnknown
	}
	if saved.pid != 0 && v.start() != nil {
		return "", changeUnknown
	}
	return plan.next.Version, nil
}
