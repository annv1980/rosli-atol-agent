package main

import (
	"context"

	"github.com/annv1980/rosli-atol-agent/windows/internal/agent"
)

// These operations deliberately cannot install, renew, stop, dispatch work or reset a journal.
type recovery struct {
	loadStopped func() (agent.Access, error)
	identify    func(string) (string, string)
	confirm     func(string) bool
	authorize   func(context.Context, string, string, agent.Access) bool
	start       func() error
}

func (r recovery) run(ctx context.Context, id, secret string, target agent.Target) error {
	if !target.Restore || target.Serial == "" || ctx.Err() != nil {
		return noGrant
	}
	saved, err := r.loadStopped()
	if err != nil {
		return err
	}
	if !saved.Valid() || saved.Public != target.Public || saved.Device != target.Device || saved.Serial != target.Serial {
		return foreignService
	}
	if !r.confirm(target.Serial) {
		return cancelled
	}
	current, err := r.loadStopped()
	if err != nil || saved != current {
		return stoppedOnly
	}
	serial, reason := r.identify(target.Serial)
	if reason != "" || serial != target.Serial {
		return unverifiedUSB
	}
	if ctx.Err() != nil || !r.authorize(ctx, id, secret, saved) {
		return noGrant
	}
	current, err = r.loadStopped()
	if err != nil || saved != current || ctx.Err() != nil {
		return stoppedOnly
	}
	if r.start() != nil {
		return startUnknown
	}
	return nil
}
