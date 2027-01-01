package main

import (
	"context"
	"errors"
	"slices"
	"time"

	"github.com/annv1980/rosli-atol-agent/windows/internal/agent"
)

// A computer has one USB owner. A disconnected device keeps its own enrollment
// and journal, so switching back never borrows another register's key.
type deviceSlots struct {
	read   func(context.Context, agent.Access) (string, string)
	saved  func(string) (agent.Access, error)
	change func(context.Context, agent.Access, agent.Access, bool, []string, func() bool) error
}

func (s installer) report(ctx context.Context, id, secret, reason string) {
	limit, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	s.cloud.Report(limit, id, secret, reason)
}

func (s installer) detectAndConnect(ctx context.Context, id, secret string, target agent.SetupTarget) error {
	if !target.Automatic || target.Restore || s.installedAccess == nil || s.devices.read == nil {
		return noGrant
	}
	current, err := s.installedAccess(target)
	if err != nil {
		s.report(ctx, id, secret, "installation_failed")
		return err
	}
	if err = s.prepareDriver(!current.Valid()); err != nil {
		if errors.Is(err, cancelled) {
			return nil
		}
		s.report(ctx, id, secret, "installation_failed")
		return err
	}
	s.status.show(checkingPage)
	number, reason := s.devices.read(ctx, current)
	if reason == "" && (number == "" || target.Serial != "" && target.Serial != number) {
		reason = "wrong_device"
	}
	if reason != "" {
		code, failure := identificationError(reason)
		s.report(ctx, id, secret, code)
		return failure
	}

	matched := current
	switching := current.Valid() && current.Serial != number
	if switching {
		matched, err = s.devices.saved(number)
		if err != nil || (matched.Valid() && matched.Serial != number) {
			s.report(ctx, id, secret, "wrong_connection")
			return conflict
		}
	}
	// The first installation may have written its key but lost its first bind.
	// Only the same provisional connection can resume without existing proof.
	if !target.Installed && matched.Public == target.Public && matched.Serial == number {
		matched = agent.Access{}
	}
	identify := func() (agent.SetupTarget, bool) {
		return s.cloud.IdentifySetup(ctx, id, secret, number, matched, current)
	}
	selected, ok := identify()
	if !ok || ctx.Err() != nil || !selected.Detect || !selected.Automatic || selected.Serial != number ||
		selected.Installed != matched.Valid() || selected.Restore || selected.ChangeVersion ||
		(!selected.Installed && selected.Public != target.Public) {
		s.report(ctx, id, secret, "wrong_connection")
		return conflict
	}
	change := func(next agent.Access) error {
		if selected.PreviousPrints == nil {
			return noGrant
		}
		return s.devices.change(ctx, current, next, selected.Installed, *selected.PreviousPrints, func() bool {
			again, ok := identify()
			return ok && again.Public == selected.Public && again.Device == selected.Device &&
				again.Serial == number && again.Installed == selected.Installed && again.Detect && ctx.Err() == nil &&
				again.PreviousPrints != nil && slices.Equal(*selected.PreviousPrints, *again.PreviousPrints)
		})
	}
	if selected.Installed {
		if matched.Public != selected.Public || matched.Serial != number || matched.Device != selected.Device {
			s.report(ctx, id, secret, "wrong_connection")
			return conflict
		}
		if switching {
			s.status.show(installingPage)
			if err := change(matched); err != nil {
				s.report(ctx, id, secret, "installation_failed")
				return err
			}
		}
		matched.ID, matched.Secret = id, secret
		return s.waitForBinding(ctx, matched, true, true)
	}
	install := s.install
	if switching {
		install = func(next agent.Access) (agent.Access, error) { return next, change(next) }
	}
	return s.enroll(ctx, id, secret, number, selected, install)
}
