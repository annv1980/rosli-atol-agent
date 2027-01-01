package main

import (
	"context"
	"os"
	"path/filepath"
	"time"

	"github.com/annv1980/rosli-atol-agent/windows/internal/agent"
	"github.com/annv1980/rosli-atol-agent/windows/internal/windowsservice"
	"golang.org/x/sys/windows"
	"golang.org/x/sys/windows/svc/mgr"
)

func serviceDirectory() (string, error) {
	root, err := windows.KnownFolderPath(windows.FOLDERID_ProgramFiles, 0)
	if err != nil {
		return "", foreignService
	}
	return filepath.Join(root, windowsservice.Name), nil
}

// An existing service may be polling. Its work lock also protects the USB
// child and is held for the complete read, including closing the driver.
func readSerial(ctx context.Context, current agent.Access) (string, string) {
	if !current.Valid() {
		return identifyUSB("")
	}
	dir, err := serviceDirectory()
	if err != nil {
		return "", "wrong_device"
	}
	unlock, err := lockInstallation()
	if err != nil {
		return "", "device_busy"
	}
	defer unlock()
	path := filepath.Join(dir, serviceFile)
	reserve := func() func() {
		release, _ := windowsservice.ExcludeWork(path)
		return release
	}
	return readExclusive(ctx, current, reserve, func(take func()) {
		pauseForDetection(ctx, dir, path, current, take)
	}, func() (agent.Access, error) { return windowsservice.Load(dir) }, identifyUSB)
}

// Only the matching installed worker can be asked to yield a warm driver.
// Other versions retain the existing exclusive-lock-only detection path.
func pauseForDetection(ctx context.Context, dir, path string, current agent.Access, take func()) {
	m, err := mgr.Connect()
	if err != nil {
		return
	}
	defer m.Disconnect()
	service, err := m.OpenService(windowsservice.Name)
	if err != nil {
		return
	}
	defer service.Close()
	flow := installedVersionFlow(dir, service)
	previous, err := flow.current()
	if err != nil || previous.access != current || previous.pid == 0 || !verifiedService(service, path) {
		return
	}
	windowsservice.PauseIdle(service, previous.pid, func() {
		if now, err := flow.current(); err == nil && now == previous && ctx.Err() == nil {
			take()
		}
	})
}

func savedDevice(number string) (agent.Access, error) {
	dir, err := serviceDirectory()
	if err != nil {
		return agent.Access{}, err
	}
	slot, err := deviceDirectory(dir, number)
	if err != nil {
		return agent.Access{}, err
	}
	if _, e := os.Lstat(slot); os.IsNotExist(e) {
		return agent.Access{}, nil
	}
	if !plainDirectory(slot) || !plainDirectory(filepath.Join(slot, windowsservice.JournalDir)) {
		return agent.Access{}, conflict
	}
	saved, err := windowsservice.Load(slot)
	if err != nil || !saved.Valid() || saved.Serial != number {
		return agent.Access{}, conflict
	}
	return saved, nil
}

func slotReady(dir string, expected agent.Access) bool {
	state, _, err := installed(dir)
	if err != nil || (state.Active != identity(agent.Version, image) && !earlierSlotImage(state.Active)) {
		return false
	}
	current, err := windowsservice.Load(dir)
	if err != nil || current != expected || !plainDirectory(filepath.Join(dir, windowsservice.JournalDir)) {
		return false
	}
	_, err = agent.LoadRestart(dir, current)
	return os.IsNotExist(err)
}

func stageDevice(dir string, next agent.Access) error {
	sid, _, _, err := windows.LookupSID("", "NT SERVICE\\"+windowsservice.Name)
	if err != nil {
		return conflict
	}
	if os.WriteFile(filepath.Join(dir, serviceFile), image, 0755) != nil ||
		saveVersions(dir, installationVersions{Active: identity(agent.Version, image), ServerProof: agent.ServerProof(next)}) != nil ||
		windowsservice.Prepare(dir, sid, next) != nil || !slotReady(dir, next) {
		return changeUnknown
	}
	return nil
}

func switchDevice(ctx context.Context, old, next agent.Access, returning bool, prints []string, allow func() bool) error {
	unlock, err := lockInstallation()
	if err != nil {
		return err
	}
	defer unlock()
	dir, err := serviceDirectory()
	if err != nil || !old.Valid() || !next.Valid() || old.Public == next.Public || old.Serial == next.Serial {
		return conflict
	}
	parked, err := deviceDirectory(dir, old.Serial)
	if err != nil {
		return err
	}
	slot, err := deviceDirectory(dir, next.Serial)
	if err != nil {
		return err
	}
	if _, err := os.Lstat(parked); !os.IsNotExist(err) {
		return conflict
	}
	manager, err := mgr.Connect()
	if err != nil {
		return foreignService
	}
	defer manager.Disconnect()
	service, err := manager.OpenService(windowsservice.Name)
	if err != nil {
		return foreignService
	}
	defer service.Close()
	flow := installedVersionFlow(dir, service)
	previous, err := flow.current()
	if err != nil || previous.access != old || previous.pid == 0 || !slotReady(dir, old) {
		return conflict
	}
	idle := func() bool {
		return agent.ReadyForSwitch(filepath.Join(dir, windowsservice.JournalDir), old, prints)
	}
	if !idle() {
		return changeBusy
	}
	if returning {
		if !plainDirectory(slot) || !slotReady(slot, next) {
			return conflict
		}
	} else {
		if _, e := os.Lstat(slot); !os.IsNotExist(e) {
			return conflict
		}
		slot, err = os.MkdirTemp(filepath.Dir(dir), "."+windowsservice.Name+"-stage-")
		if err != nil {
			return conflict
		}
		// These are our unstarted files only. A successful rename moves
		// the protected directory away from this temporary path.
		defer func(path string) {
			for _, name := range []string{windowsservice.JournalDir, windowsservice.AccessFile, versionFile, serviceFile} {
				_ = os.Remove(filepath.Join(path, name))
			}
			_ = os.Remove(path)
		}(slot)
		if err := stageDevice(slot, next); err != nil {
			return err
		}
	}
	if !flow.finishIdle(previous.pid, func() bool {
		now, e := flow.current()
		if e != nil || now != previous || !idle() || !slotReady(slot, next) || !allow() {
			return false
		}
		number, reason := identifyUSB(next.Serial)
		return reason == "" && number == next.Serial && ctx.Err() == nil
	}) {
		return changeBusy
	}
	stopped, err := flow.current()
	if err != nil || stopped.pid != 0 || stopped.access != old {
		return changeUnknown
	}
	if !idle() || !slotReady(slot, next) || !slotReady(dir, old) {
		if flow.start() != nil {
			return changeUnknown
		}
		return changeBusy
	}
	if err = exchangeDirectories(dir, parked, slot, os.Rename); err != nil {
		if err == conflict && slotReady(dir, old) && flow.start() == nil {
			return conflict
		}
		return changeUnknown
	}
	if !slotReady(dir, next) {
		return changeUnknown
	}
	// Once the protected directories have changed, a cancelled HTTP
	// request must not leave the registered Windows service stopped.
	startCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 30*time.Second)
	defer cancel()
	_, err = nextWorker(startCtx, service, previous.pid, false)
	return err
}
