package main

import (
	"context"
	"github.com/annv1980/rosli-atol-agent/windows/internal/agent"
)

// This path cannot open USB, launch another worker or stop a service.
type reconnect struct {
	current   func() (agent.Access, uint32, error)
	ask       func(uint32, bool) bool
	confirm   func(string) bool
	authorize func(context.Context, string, string, agent.Access) bool
}

func (r reconnect) run(ctx context.Context, id, secret string, target agent.Target) error {
	saved, pid, err := r.current()
	if err != nil || pid == 0 || !target.Restore || !saved.Valid() || target.Device != saved.Device || target.Serial != saved.Serial || target.Public != saved.Public {
		return foreignService
	}
	same := func() bool {
		current, p, e := r.current()
		return e == nil && p == pid && current == saved && ctx.Err() == nil
	}
	if ctx.Err() != nil || !r.ask(pid, false) {
		return notIdle
	}
	if !r.confirm(target.Serial) {
		return cancelled
	}
	if !same() || !r.authorize(ctx, id, secret, saved) {
		return noGrant
	}
	if !same() || !r.ask(pid, true) || !same() {
		return reconnectUnknown
	}
	return nil
}
