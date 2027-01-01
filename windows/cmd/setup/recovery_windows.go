package main

import (
	"context"
	"os"
	"path/filepath"

	"github.com/annv1980/rosli-atol-agent/windows/internal/agent"
	"github.com/annv1980/rosli-atol-agent/windows/internal/windowsservice"
	"golang.org/x/sys/windows/svc"
	"golang.org/x/sys/windows/svc/mgr"
)

func restoreService(ctx context.Context, id, secret string, target agent.Target, dir string, service *mgr.Service) (setupPage, error) {
	state, err := service.Query()
	if err != nil {
		return setupPage{}, stoppedOnly
	}
	current := func() (agent.Access, uint32, error) {
		a, s, e := installationState(service, dir)
		if e != nil || s.State != svc.Running {
			return agent.Access{}, 0, foreignService
		}
		return a, s.ProcessId, nil
	}
	restart := restartFlow(dir, service, current)
	if state.State == svc.Running {
		flow := reconnect{
			current: current,
			ask: func(pid uint32, apply bool) bool {
				if apply {
					return windowsservice.Request(service, pid, windowsservice.Reconnect)
				}
				return windowsservice.Request(service, pid, windowsservice.Probe)
			},
			confirm: func(serial string) bool {
				return showPage(reconnectPage(serial))
			},
			authorize: agent.NewCloud().AllowReconnect,
		}
		return recoverRunning(ctx, id, secret, target, flow, restart)
	}
	if state.State != svc.Stopped {
		return setupPage{}, stoppedOnly
	}
	flow := recovery{
		loadStopped: func() (agent.Access, error) {
			saved, status, err := installationState(service, dir)
			if err != nil {
				return agent.Access{}, err
			}
			if status.State != svc.Stopped {
				return agent.Access{}, stoppedOnly
			}
			return saved, nil
		},
		identify: agent.RecoveryIdentity,
		confirm: func(serial string) bool {
			return showPage(startPage(serial))
		},
		authorize: agent.NewCloud().AllowStart,
		start:     func() error { return service.Start() },
	}
	if err := flow.run(ctx, id, secret, target); err != nil {
		return setupPage{}, err
	}
	saved, err := windowsservice.Load(dir)
	if err != nil {
		return setupPage{}, foreignService
	}
	pending, err := agent.LoadRestart(dir, saved)
	if os.IsNotExist(err) {
		return requestSent, nil
	}
	if err != nil {
		return setupPage{}, foreignService
	}
	displayStage(restartWait)
	pid, err := nextWorker(ctx, service, pending.PID, true)
	if err != nil {
		return setupPage{}, restartUnconfirmed
	}
	return restart.verifyReplacement(ctx, saved, pending, pid)
}

func installationState(service *mgr.Service, dir string) (agent.Access, svc.Status, error) {
	path := filepath.Join(dir, serviceFile)
	if !verifiedService(service, path) {
		// Preserve cooperative reconnect for the original local 1.0.1 and
		// for our own confirmed one-step rollback. Restart still requires the exact image.
		versions, _, e := installed(dir)
		rollback := versions.ReturnedFrom == identity(agent.Version, image).SHA256 && earlier(versions.Active.Version, agent.Version)
		if e != nil || !configuredService(service, path) || (!earlierSlotImage(versions.Active) && !rollback) {
			return agent.Access{}, svc.Status{}, foreignService
		}
	}
	journal, err := os.Lstat(filepath.Join(dir, windowsservice.JournalDir))
	if err != nil || !journal.IsDir() {
		return agent.Access{}, svc.Status{}, foreignService
	}
	saved, err := windowsservice.Load(dir)
	if err != nil {
		return agent.Access{}, svc.Status{}, foreignService
	}
	status, err := service.Query()
	if err != nil {
		return agent.Access{}, svc.Status{}, queryUnknown
	}
	return saved, status, nil
}
