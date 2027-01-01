package main

import (
	"context"
	"path/filepath"

	"github.com/annv1980/rosli-atol-agent/windows/internal/agent"
	"github.com/annv1980/rosli-atol-agent/windows/internal/windowsservice"
	"golang.org/x/sys/windows/svc"
	"golang.org/x/sys/windows/svc/mgr"
)

func changeInstalledVersion(ctx context.Context, id, secret string, target agent.SetupTarget, dir string, service *mgr.Service) (setupPage, error) {
	flow := installedVersionFlow(dir, service)
	version, err := flow.run(ctx, id, secret, target)
	if err != nil {
		return setupPage{}, err
	}
	return installedVersion(version), nil
}

func installedVersionFlow(dir string, service *mgr.Service) versionChange {
	return versionChange{
		dir: dir, image: image, version: agent.Version,
		current: func() (serviceInstance, error) {
			if !configuredService(service, filepath.Join(dir, serviceFile)) {
				return serviceInstance{}, foreignService
			}
			saved, err := windowsservice.Load(dir)
			if err != nil {
				return serviceInstance{}, foreignService
			}
			state, err := service.Query()
			if err == nil && state.State == svc.Running && state.ProcessId != 0 {
				return serviceInstance{saved, state.ProcessId}, nil
			}
			if err == nil && state.State == svc.Stopped {
				return serviceInstance{access: saved}, nil
			}
			return serviceInstance{}, notIdle
		},
		ready: func(a agent.Access) bool {
			return agent.ReadyForReplacement(filepath.Join(dir, windowsservice.JournalDir), a)
		},
		confirm: func(serial string, p versionPlan) bool {
			if p.rollback && earlier(p.next.Version, "1.0.3") &&
				!agent.MatchesPrevious(filepath.Join(dir, previousFile), p.next.Version, p.next.SHA256) {
				return false
			}
			return showPage(versionPrompt(serial, p))
		},
		authorize:  agent.NewCloud().AllowReplacement,
		finishIdle: func(pid uint32, allow func() bool) bool { return windowsservice.FinishIdle(service, pid, allow) },
		start:      func() error { return service.Start() },
	}
}
