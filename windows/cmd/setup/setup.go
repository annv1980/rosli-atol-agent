package main

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"time"

	"github.com/annv1980/rosli-atol-agent/windows/internal/agent"
)

// Setup can inspect an expiring grant and verify the service's key. Only
// the running service can complete binding or request work.
type setupCloud interface {
	IdentifySetup(context.Context, string, string, string, agent.Access, agent.Access) (agent.SetupTarget, bool)
	ReadSetup(context.Context, string, string) (agent.SetupTarget, bool)
	Report(context.Context, string, string, string)
	Bound(context.Context, agent.Access) bool
	CheckPOS(context.Context, agent.Access, bool) (bool, bool, time.Duration)
}

type installer struct {
	devices           deviceSlots
	status            stageDisplay
	manageService     func(context.Context, string, string, agent.SetupTarget) (setupPage, error)
	cloud             setupCloud
	prepareDriver     func(newConnection bool) error
	identify          func(expected string) (string, string)
	confirmTransition func(serial string) bool
	installedAccess   func(agent.SetupTarget) (agent.Access, error)
	install           func(agent.Access) (agent.Access, error)
}

var cancelled = errors.New("installation cancelled")

func (s installer) run(ctx context.Context, id, secret string) error {
	target, ok := s.cloud.ReadSetup(ctx, id, secret)
	if !ok {
		return noGrant
	}
	if target.ChangeVersion {
		if !target.Restore || target.WorkPending == nil {
			return noGrant
		}
		if *target.WorkPending {
			return changeBusy
		}
	}
	if target.Restore {
		if s.manageService == nil {
			return noGrant
		}
		return s.status.serviceResult(s.manageService(ctx, id, secret, target))
	}
	if target.Detect {
		return s.detectAndConnect(ctx, id, secret, target)
	}
	if target.Automatic {
		if s.installedAccess == nil {
			return unconfirmed
		}
		existing, err := s.installedAccess(target)
		if err != nil {
			return err
		}
		if target.Installed {
			if !existing.Valid() || existing.Serial != target.Serial || existing.Public != target.Public || existing.Device != target.Device {
				return conflict
			}
			existing.ID, existing.Secret = id, secret
			return s.waitForBinding(ctx, existing, true, true)
		}
	}
	report := func(reason string) { s.report(ctx, id, secret, reason) }
	if err := s.prepareDriver(target.Serial == ""); err != nil {
		if errors.Is(err, cancelled) {
			return nil
		}
		report("installation_failed")
		return err
	}
	serial, reason := s.identify(target.Serial)
	if reason == "" && target.Serial != "" && serial != target.Serial {
		reason = "wrong_device"
	}
	if reason != "" {
		code, err := identificationError(reason)
		report(code)
		return err
	}
	if target.Serial != "" && !s.confirmTransition(serial) {
		return nil
	}

	// A long download or an unattended confirmation can outlive the grant.
	// Do not write Windows service state against a stale target.
	current, valid := s.cloud.ReadSetup(ctx, id, secret)
	if ctx.Err() != nil || !valid || current != target {
		return noGrant
	}
	return s.enroll(ctx, id, secret, serial, target, s.install)
}

func (s installer) enroll(ctx context.Context, id, secret, serial string, target agent.SetupTarget, install func(agent.Access) (agent.Access, error)) error {
	var token [32]byte
	if _, err := rand.Read(token[:]); err != nil {
		return unconfirmed
	}
	a := agent.Access{ID: id, Secret: secret, Public: target.Public, Serial: serial, Device: target.Device, Token: hex.EncodeToString(token[:])}
	if !a.Valid() {
		return noGrant
	}
	s.status.show(installingPage)
	saved, err := install(a)
	if errors.Is(err, conflict) {
		s.report(ctx, id, secret, "wrong_connection")
		return conflict
	}
	if err != nil && target.Detect {
		s.report(ctx, id, secret, "installation_failed")
		if _, ok := err.(*setupFailure); ok {
			return err
		}
	}
	if err != nil || !saved.Valid() || saved.ID != a.ID || saved.Public != a.Public || saved.Serial != a.Serial || saved.Device != a.Device {
		return unconfirmed
	}
	return s.waitForBinding(ctx, saved, target.Automatic, false)
}

func (s installer) waitForBinding(ctx context.Context, access agent.Access, automatic, resume bool) error {
	// Keep the service's original one-minute probe window. Thereafter the
	// server owns the deadline of the current read and its completion job.
	deadline := time.Now().Add(time.Minute)
	bound := false
	for ctx.Err() == nil && time.Now().Before(deadline) {
		probe, cancel := context.WithDeadline(ctx, deadline)
		if !bound && s.cloud.Bound(probe, access) {
			bound = true
			if automatic {
				s.status.show(checkingPOSPage)
			}
		}
		ready := bound
		if automatic && bound {
			var failed bool
			var remaining time.Duration
			ready, failed, remaining = s.cloud.CheckPOS(probe, access, resume)
			resume = false
			if failed {
				cancel()
				return unconfirmed
			}
			if remaining > 0 {
				deadline = time.Now().Add(remaining)
			}
		}
		cancel()
		if ready {
			if automatic {
				s.status.show(posReadyPage)
			} else {
				s.status.show(connectedPage)
			}
			return nil
		}
		select {
		case <-ctx.Done():
			return unconfirmed
		case <-time.After(min(2*time.Second, time.Until(deadline))):
		}
	}
	return unconfirmed
}
