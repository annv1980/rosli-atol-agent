package main

import (
	"errors"
	"os"
	"path/filepath"

	"github.com/annv1980/rosli-atol-agent/windows/internal/agent"
	"github.com/annv1980/rosli-atol-agent/windows/internal/windowsservice"
	"golang.org/x/sys/windows"
	"golang.org/x/sys/windows/svc"
	"golang.org/x/sys/windows/svc/mgr"
)

// Read-only verification. Never renew a grant on disk, replace binaries,
// start a service or open a second USB handle for an already active link.
func installedAccess(target agent.SetupTarget) (agent.Access, error) {
	var empty agent.Access
	root, err := windows.KnownFolderPath(windows.FOLDERID_ProgramFiles, 0)
	if err != nil {
		return empty, foreignService
	}
	dir := filepath.Join(root, windowsservice.Name)
	m, err := mgr.Connect()
	if err != nil {
		return empty, foreignService
	}
	defer m.Disconnect()
	service, err := m.OpenService(windowsservice.Name)
	if errors.Is(err, windows.ERROR_SERVICE_DOES_NOT_EXIST) && !target.Installed {
		if _, e := os.Lstat(dir); os.IsNotExist(e) {
			return empty, nil
		}
	}
	if err != nil {
		return empty, foreignService
	}
	defer service.Close()
	path := filepath.Join(dir, serviceFile)
	if !configuredService(service, path) {
		return empty, conflict
	}
	if !verifiedService(service, path) {
		// Different builds can have the same version. Only validate a
		// running, previously enrolled service. Never manage it here.
		versions, _, e := installed(dir)
		if (!target.Installed && !target.Detect) || e != nil || versions.Active.Version != agent.Version {
			return empty, incompatibleVersion
		}
	}
	journal, err := os.Lstat(filepath.Join(dir, windowsservice.JournalDir))
	if err != nil || !journal.IsDir() {
		return empty, foreignService
	}
	local, err := windowsservice.Load(dir)
	if err != nil || !local.Valid() || !target.Detect && (local.Public != target.Public || local.Device != target.Device ||
		target.Serial != "" && local.Serial != target.Serial) {
		return empty, conflict
	}
	status, err := service.Query()
	if err != nil || (target.Installed || target.Detect) && status.State != svc.Running {
		return empty, stoppedOnly
	}
	return local, nil
}
