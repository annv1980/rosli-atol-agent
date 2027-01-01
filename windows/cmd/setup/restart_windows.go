package main

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/annv1980/rosli-atol-agent/windows/internal/agent"
	"github.com/annv1980/rosli-atol-agent/windows/internal/windowsservice"
	"golang.org/x/sys/windows"
	"golang.org/x/sys/windows/svc"
	"golang.org/x/sys/windows/svc/mgr"
)

func pinService(s *mgr.Service, dir string, pid uint32) (pinnedService, error) {
	path := filepath.Join(dir, serviceFile)
	if pid == 0 || !verifiedService(s, path) {
		return pinnedService{}, foreignService
	}
	manifest, _, err := installed(dir)
	if err != nil || manifest.Active != identity(agent.Version, image) {
		return pinnedService{}, incompatibleVersion
	}
	handle, err := windows.OpenProcess(windows.PROCESS_QUERY_LIMITED_INFORMATION|windows.SYNCHRONIZE|windows.PROCESS_TERMINATE, false, pid)
	if err != nil {
		return pinnedService{}, foreignService
	}
	closeHandle := func() { windows.CloseHandle(handle) }
	var created, exit, kernel, user windows.Filetime
	var name [32768]uint16
	size := uint32(len(name))
	matches := func() bool {
		state, e := s.Query()
		if e != nil || state.State != svc.Running || state.ProcessId != pid {
			return false
		}
		result, e := windows.WaitForSingleObject(handle, 0)
		return e == nil && result == uint32(windows.WAIT_TIMEOUT)
	}
	if windows.QueryFullProcessImageName(handle, 0, &name[0], &size) != nil || !strings.EqualFold(windows.UTF16ToString(name[:size]), path) ||
		windows.GetProcessTimes(handle, &created, &exit, &kernel, &user) != nil || !matches() {
		closeHandle()
		return pinnedService{}, foreignService
	}
	finish := func() (bool, bool) {
		if !matches() || windows.TerminateProcess(handle, 1) != nil {
			return false, false
		}
		status, e := windows.WaitForSingleObject(handle, 15000)
		return true, e == nil && status == windows.WAIT_OBJECT_0
	}
	return pinnedService{pid: pid, created: created.Nanoseconds(), matches: matches, close: closeHandle, finish: finish}, nil
}

// Only the registered SCM service can be started. One request may race a
// queued Windows recovery. Both paths still require a new process and USB proof.
func nextWorker(ctx context.Context, s *mgr.Service, old uint32, alreadyStarted bool) (uint32, error) {
	return awaitWorker(ctx, old, alreadyStarted, func() (workerState, uint32, error) {
		status, err := s.Query()
		if err != nil {
			return 0, 0, err
		}
		switch status.State {
		case svc.Running:
			return workerRunning, status.ProcessId, nil
		case svc.StartPending, svc.StopPending:
			return workerChanging, 0, nil
		case svc.Stopped:
			return workerStopped, 0, nil
		default:
			return 0, 0, queryUnknown
		}
	}, func() error {
		err := s.Start()
		if errors.Is(err, windows.ERROR_SERVICE_ALREADY_RUNNING) {
			return nil
		}
		return err
	})
}

func restartFlow(dir string, s *mgr.Service, current func() (agent.Access, uint32, error)) stalledServiceRecovery {
	return stalledServiceRecovery{
		dir: dir, journal: filepath.Join(dir, windowsservice.JournalDir),
		current: current,
		pin:     func(pid uint32) (pinnedService, error) { return pinService(s, dir, pid) },
		watch:   windowsservice.Watch,
		waitSilent: func(ctx context.Context, silent func() bool) bool {
			select {
			case <-ctx.Done():
				return false
			case <-time.After(agent.IdleResponseWindow):
				return silent()
			}
		},
		exclude: func() (func(), error) { return windowsservice.ExcludeWork(filepath.Join(dir, serviceFile)) },
		confirm: showPage, display: displayStage,
		authorize: agent.NewCloud().AllowRestart,
		packageMatches: func(expected string) bool {
			exe, err := os.Executable()
			return err == nil && matchesPackage(exe, installationTrailer, expected)
		},
		running: func(ctx context.Context, old uint32) (uint32, error) { return nextWorker(ctx, s, old, false) },
		check:   windowsservice.WaitCheck,
	}
}
