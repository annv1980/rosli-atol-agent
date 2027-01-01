package main

import (
	"context"
	"os"

	"github.com/annv1980/rosli-atol-agent/windows/internal/agent"
)

// Silence is only a reason to run the independent checks. A failed
// authorization or a lost response after reconnect cannot escalate to force.
func recoverRunning(ctx context.Context, id, secret string, target agent.Target, flow reconnect, restart stalledServiceRecovery) (setupPage, error) {
	saved, _, e := restart.current()
	if e != nil {
		return setupPage{}, e
	}
	// A request left by an interrupted helper is a check, never a normal
	// reconnect. Do not lose that check even if the previous worker wakes.
	if _, e = agent.LoadRestart(restart.dir, saved); !os.IsNotExist(e) {
		if e != nil {
			return setupPage{}, foreignService
		}
		return restart.run(ctx, id, secret, target)
	}
	err := flow.run(ctx, id, secret, target)
	if err != notIdle || ctx.Err() != nil {
		return reconnectAccepted, err
	}
	return restart.run(ctx, id, secret, target)
}

// Keep a reference to the original process object. A PID may be reused.
type pinnedService struct {
	pid     uint32
	created int64
	matches func() bool
	finish  func() (bool, bool)
	close   func()
}

func (p pinnedService) original(r agent.RestartRequest) bool {
	return p.pid == r.PID && p.created == r.Created
}

type stalledServiceRecovery struct {
	dir, journal   string
	current        func() (agent.Access, uint32, error)
	pin            func(uint32) (pinnedService, error)
	watch          func(uint32) (func() bool, func(), error)
	waitSilent     func(context.Context, func() bool) bool
	exclude        func() (func(), error)
	confirm        func(setupPage) bool
	display        stageDisplay
	authorize      func(context.Context, string, string, agent.Access) (agent.RestartGrant, bool)
	packageMatches func(string) bool
	running        func(context.Context, uint32) (uint32, error)
	check          func(uint32) (bool, bool)
}

func (f stalledServiceRecovery) run(ctx context.Context, id, secret string, target agent.Target) (setupPage, error) {
	saved, pid, err := f.current()
	if err != nil || !target.Restore || !saved.Valid() || saved.Serial != target.Serial || saved.Public != target.Public || saved.Device != target.Device || ctx.Err() != nil {
		return setupPage{}, foreignService
	}
	original, err := f.pin(pid)
	if err != nil {
		return setupPage{}, foreignService
	}
	defer original.close()
	prior, err := agent.LoadRestart(f.dir, saved)
	if err != nil && !os.IsNotExist(err) {
		return setupPage{}, foreignService
	}
	if prior.ID != "" && !original.original(prior) {
		return f.resume(ctx, id, secret, saved, prior, original)
	}
	silent, closeWatch, err := f.watch(original.pid)
	if err != nil {
		return setupPage{}, foreignService
	}
	defer closeWatch()
	if !f.waitSilent(ctx, silent) {
		if prior.ID != "" && ctx.Err() == nil && !silent() {
			// The previous helper disappeared before it could request exit.
			return f.resume(ctx, id, secret, saved, prior, original)
		}
		return setupPage{}, notIdle
	}
	request, err := f.replace(ctx, id, secret, saved, original, prior, silent)
	if err != nil {
		return setupPage{}, err
	}
	pid, err = f.running(ctx, original.pid)
	if err != nil || pid == 0 {
		return setupPage{}, restartUnconfirmed
	}
	return f.verifyReplacement(ctx, saved, request, pid)
}

func (f stalledServiceRecovery) resume(ctx context.Context, id, secret string, a agent.Access, prior agent.RestartRequest, p pinnedService) (setupPage, error) {
	grant, ok := f.authorize(ctx, id, secret, a)
	if !ok || !f.packageMatches(grant.Package) || grant.Receipt != prior.Receipt {
		return setupPage{}, noGrant
	}
	f.display.show(restartWait)
	return f.verify(ctx, a, prior, p)
}

func (f stalledServiceRecovery) replace(ctx context.Context, id, secret string, a agent.Access, p pinnedService, prior agent.RestartRequest, silent func() bool) (agent.RestartRequest, error) {
	var request agent.RestartRequest
	same := func() bool {
		current, pid, err := f.current()
		return err == nil && pid == p.pid && current == a && p.matches() && ctx.Err() == nil && silent()
	}
	if !same() {
		return request, notIdle
	}
	// Check both the driver and the journal before offering the action.
	unlock, err := f.exclude()
	if err != nil {
		return request, restartBusy
	}
	receipt, ready := agent.RestartReceipt(f.journal, a)
	unlock()
	if !ready || !same() {
		return request, restartBusy
	}
	if !f.confirm(restartPrompt(a.Serial)) {
		return request, cancelled
	}
	f.display.show(restartWait)
	// Keep exclusion across the server decision and the actual exit. A late
	// worker cannot acquire a work lease, issue a command or change the journal.
	unlock, err = f.exclude()
	if err != nil {
		return request, restartBusy
	}
	defer unlock()
	current, ok := agent.RestartReceipt(f.journal, a)
	if !ok || current != receipt || !same() {
		return request, restartBusy
	}
	grant, ok := f.authorize(ctx, id, secret, a)
	if !ok || !f.packageMatches(grant.Package) {
		return request, noGrant
	}
	if grant.Receipt != receipt || !same() {
		return request, restartBusy
	}
	if prior.ID != "" {
		if prior.Receipt != receipt || !p.original(prior) {
			return request, restartBusy
		}
		request = prior
	} else {
		request = agent.RestartRequest{ID: id, Public: a.Public, Device: a.Device, Serial: a.Serial, Receipt: receipt, PID: p.pid, Created: p.created}
		if !request.Store(f.dir, a) {
			return request, conflict
		}
	}
	if !same() {
		if prior.ID == "" {
			request.Release(f.dir, a)
		}
		return request, restartBusy
	}
	sent, exited := p.finish()
	if !sent && prior.ID == "" && p.matches() {
		request.Release(f.dir, a)
	}
	if !sent || !exited {
		return request, restartUnconfirmed
	}
	return request, nil
}

func (f stalledServiceRecovery) verifyReplacement(ctx context.Context, a agent.Access, r agent.RestartRequest, pid uint32) (setupPage, error) {
	next, err := f.pin(pid)
	if err != nil {
		return setupPage{}, restartUnconfirmed
	}
	defer next.close()
	if next.original(r) {
		return setupPage{}, restartUnconfirmed
	}
	return f.verify(ctx, a, r, next)
}

func (f stalledServiceRecovery) verify(ctx context.Context, a agent.Access, r agent.RestartRequest, next pinnedService) (setupPage, error) {
	pid := next.pid
	if !next.matches() || ctx.Err() != nil {
		return setupPage{}, restartUnconfirmed
	}
	connected, verified := f.check(pid)
	current, currentPID, err := f.current()
	if !connected || ctx.Err() != nil || err != nil || current != a || currentPID != pid || !next.matches() {
		return setupPage{}, restartUnconfirmed
	}
	if !verified {
		if r.Receipt != "" {
			return restartDisputed, nil
		}
		return setupPage{}, restartUnconfirmed
	}
	if !agent.ReadyForReplacement(f.journal, a) || !r.Release(f.dir, a) {
		return setupPage{}, restartUnconfirmed
	}
	if next.original(r) {
		return reconnectAccepted, nil
	}
	return restartReady(a.Serial), nil
}
