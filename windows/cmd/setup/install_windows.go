package main

import (
	"bytes"
	_ "embed"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"time"

	"github.com/annv1980/rosli-atol-agent/windows/internal/agent"
	"github.com/annv1980/rosli-atol-agent/windows/internal/windowsservice"
	"golang.org/x/sys/windows"
	"golang.org/x/sys/windows/svc"
	"golang.org/x/sys/windows/svc/mgr"
)

//go:embed RosliAtolExample.exe
var image []byte

const account = `NT AUTHORITY\LocalService`

func configuredService(s *mgr.Service, path string) bool {
	cfg, err := s.Config()
	if err != nil || cfg.BinaryPathName != syscall.EscapeArg(path) || !strings.EqualFold(cfg.ServiceStartName, account) ||
		cfg.StartType != mgr.StartAutomatic || cfg.SidType != windows.SERVICE_SID_TYPE_UNRESTRICTED || cfg.ServiceType != windows.SERVICE_WIN32_OWN_PROCESS {
		return false
	}
	return true
}

func verifiedService(s *mgr.Service, path string) bool {
	if !configuredService(s, path) {
		return false
	}
	data, err := os.ReadFile(path)
	return err == nil && bytes.Equal(data, image)
}

func install(a agent.Access) (agent.Access, error) {
	unlock, err := lockInstallation()
	if err != nil {
		return a, err
	}
	defer unlock()
	root, err := windows.KnownFolderPath(windows.FOLDERID_ProgramFiles, 0)
	if err != nil {
		return a, err
	}
	dir := filepath.Join(root, windowsservice.Name)
	path := filepath.Join(dir, "RosliAtolExample.exe")
	m, err := mgr.Connect()
	if err != nil {
		return a, err
	}
	defer m.Disconnect()
	s, err := m.OpenService(windowsservice.Name)
	if err == nil {
		defer s.Close()
		if !verifiedService(s, path) {
			return a, conflict
		}
		status, e := s.Query()
		if e != nil {
			return a, e
		}
		saved, e := windowsservice.Renew(dir, a)
		if e != nil {
			return a, conflict
		}
		if status.State == svc.Stopped {
			e = s.Start()
		}
		return saved, e
	}
	if !errors.Is(err, windows.ERROR_SERVICE_DOES_NOT_EXIST) {
		return a, err
	}
	if err = os.Mkdir(dir, 0755); err != nil {
		return a, conflict
	}
	// Nothing can have executed before Start. On ambiguous start, keep the
	// binary, protected access and journal for recovery by this same setup.
	cleanup := true
	defer func() {
		if cleanup {
			if s != nil {
				s.Delete()
			}
			os.Remove(filepath.Join(dir, windowsservice.AccessFile))
			os.Remove(filepath.Join(dir, windowsservice.JournalDir))
			os.Remove(filepath.Join(dir, versionFile))
			os.Remove(path)
			os.Remove(dir)
		}
		if s != nil {
			s.Close()
		}
	}()
	if err = os.WriteFile(path, image, 0755); err != nil {
		return a, err
	}
	if err = saveVersions(dir, installationVersions{Active: identity(agent.Version, image), ServerProof: agent.ServerProof(a)}); err != nil {
		return a, err
	}
	s, err = m.CreateService(windowsservice.Name, path, mgr.Config{
		StartType: mgr.StartManual, ServiceStartName: account, DisplayName: "Росли — пример службы АТОЛ",
		SidType: windows.SERVICE_SID_TYPE_UNRESTRICTED,
	})
	if err != nil {
		return a, err
	}
	sid, _, _, err := windows.LookupSID("", `NT SERVICE\`+windowsservice.Name)
	if err != nil {
		return a, err
	}
	if err = windowsservice.Prepare(dir, sid, a); err != nil {
		return a, err
	}
	if err = s.SetRecoveryActions([]mgr.RecoveryAction{{Type: mgr.ServiceRestart, Delay: 10 * time.Second}, {Type: mgr.ServiceRestart, Delay: time.Minute}}, 86400); err != nil {
		return a, err
	}
	// Enable automatic startup only after the key and journal are ready.
	// Leave the account, service identity and executable untouched.
	if err = windows.ChangeServiceConfig(s.Handle, windows.SERVICE_NO_CHANGE, mgr.StartAutomatic, windows.SERVICE_NO_CHANGE,
		nil, nil, nil, nil, nil, nil, nil); err != nil {
		return a, err
	}
	cleanup = false
	return a, s.Start()
}
