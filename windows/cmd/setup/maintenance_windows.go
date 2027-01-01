package main

import (
	"context"
	"os"
	"path/filepath"

	"github.com/annv1980/rosli-atol-agent/windows/internal/agent"
	"github.com/annv1980/rosli-atol-agent/windows/internal/windowsservice"
	"golang.org/x/sys/windows"
	"golang.org/x/sys/windows/svc/mgr"
)

// Serializes local service changes even when two elevated setup files were opened.
func lockInstallation() (func(), error) {
	name, _ := windows.UTF16PtrFromString("Global\\" + windowsservice.Name + "-Installation")
	handle, err := windows.CreateMutex(nil, false, name)
	if err != nil {
		if handle != 0 {
			windows.CloseHandle(handle)
		}
		return nil, conflict
	}
	return func() { windows.CloseHandle(handle) }, nil
}

// Keep the lock across both approval and the actual operation. Returning
// the result to the caller closes SCM handles before opening the final UI.
func manageInstalledService(ctx context.Context, id, secret string, target agent.SetupTarget) (setupPage, error) {
	if target.ChangeVersion {
		exe, err := os.Executable()
		if err != nil || !matchesPackage(exe, installationTrailer, target.PackageDigest) {
			return setupPage{}, noGrant
		}
	}
	unlock, err := lockInstallation()
	if err != nil {
		return setupPage{}, err
	}
	defer unlock()
	root, err := windows.KnownFolderPath(windows.FOLDERID_ProgramFiles, 0)
	if err != nil {
		return setupPage{}, foreignService
	}
	dir := filepath.Join(root, windowsservice.Name)
	if target.ChangeVersion {
		folder, err := os.Lstat(dir)
		if err != nil || !folder.IsDir() {
			return setupPage{}, foreignService
		}
	}
	m, err := mgr.Connect()
	if err != nil {
		return setupPage{}, foreignService
	}
	defer m.Disconnect()
	service, err := m.OpenService(windowsservice.Name)
	if err != nil {
		return setupPage{}, foreignService
	}
	defer service.Close()
	if target.ChangeVersion {
		return changeInstalledVersion(ctx, id, secret, target, dir, service)
	}
	return restoreService(ctx, id, secret, target.Target, dir, service)
}
