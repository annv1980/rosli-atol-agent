//go:build atol_native

package main

import (
	"bytes"
	_ "embed"
	"errors"
	"fmt"
	"github.com/annv1980/rosli-atol-agent/internal/hardware"
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"time"

	"golang.org/x/sys/windows"
	"golang.org/x/sys/windows/svc"
	"golang.org/x/sys/windows/svc/mgr"
)

//go:embed Rosli-ATOL-Lab.exe
var serviceImage []byte

const account = `NT AUTHORITY\LocalService`

func main() {
	if len(os.Args) != 2 || (os.Args[1] != "install" && os.Args[1] != "remove") {
		fmt.Println("Для учебной Windows запустите с аргументом install или remove.")
		os.Exit(2)
	}
	if err := run(os.Args[1]); err != nil {
		fmt.Fprintln(os.Stderr, "Операция на стенде не подтверждена. Проверьте права администратора и состояние RosliAtolLab.")
		os.Exit(1)
	}
}

func run(action string) error {
	root, err := windows.KnownFolderPath(windows.FOLDERID_ProgramFiles, 0)
	if err != nil {
		return err
	}
	path := filepath.Join(root, hardware.ServiceName, "Rosli-ATOL-Lab.exe")
	manager, err := mgr.Connect()
	if err != nil {
		return err
	}
	defer manager.Disconnect()
	if action == "remove" {
		return remove(manager, path)
	}
	if err := linkAndInstall(func() error { return install(manager, path) }); err != nil {
		return err
	}
	service, err := existing(manager, path)
	if err != nil {
		return err
	}
	defer service.Close()
	return waitFor(service, svc.Running)
}

func existing(manager *mgr.Mgr, path string) (*mgr.Service, error) {
	service, err := manager.OpenService(hardware.ServiceName)
	if err != nil {
		return nil, err
	}
	cfg, err := service.Config()
	if err != nil || cfg.BinaryPathName != syscall.EscapeArg(path) || !strings.EqualFold(cfg.ServiceStartName, account) {
		service.Close()
		return nil, errors.New("different lab installation")
	}
	file, readErr := os.ReadFile(path)
	if readErr != nil || !bytes.Equal(file, serviceImage) {
		service.Close()
		return nil, errors.New("lab image mismatch")
	}
	return service, nil
}

func install(manager *mgr.Mgr, path string) error {
	service, err := existing(manager, path)
	if err == nil {
		defer service.Close()
		return waitFor(service, svc.Running)
	}
	if !errors.Is(err, windows.ERROR_SERVICE_DOES_NOT_EXIST) {
		return err
	}
	dir := filepath.Dir(path)
	if err := os.Mkdir(dir, 0755); err != nil {
		return err
	}
	if err := os.WriteFile(path, serviceImage, 0755); err != nil {
		os.Remove(path)
		os.Remove(dir)
		return err
	}
	service, err = manager.CreateService(hardware.ServiceName, path, mgr.Config{
		StartType: mgr.StartAutomatic, ServiceStartName: account, DisplayName: "Rosli ATOL (Lab)",
	})
	if err != nil {
		os.Remove(path)
		os.Remove(dir)
		return err
	}
	if err = provision(service, dir); err == nil {
		err = startNew(service)
	}
	service.Close()
	// Roll back only this invocation's new service. An ambiguous response
	// from the cloud occurs later and must not tear down a working link.
	if err != nil {
		return errors.Join(err, remove(manager, path))
	}
	return nil
}

func startNew(service *mgr.Service) error {
	if err := service.SetRecoveryActions([]mgr.RecoveryAction{
		{Type: mgr.ServiceRestart, Delay: 10 * time.Second}, {Type: mgr.ServiceRestart, Delay: time.Minute},
	}, 86400); err != nil {
		return err
	}
	if err := service.Start(); err != nil {
		return err
	}
	return waitFor(service, svc.Running)
}

func waitFor(service *mgr.Service, target svc.State) error {
	for i := 0; i < 100; i++ {
		status, err := service.Query()
		if err != nil {
			return err
		}
		if status.State == target {
			return nil
		}
		time.Sleep(100 * time.Millisecond)
	}
	return errors.New("service timeout")
}

func remove(manager *mgr.Mgr, path string) error {
	service, err := existing(manager, path)
	if err != nil {
		return err
	}
	defer service.Close()
	status, err := service.Query()
	if err != nil {
		return err
	}
	if status.State != svc.Stopped {
		if _, err := service.Control(svc.Stop); err != nil {
			return err
		}
		if err := waitFor(service, svc.Stopped); err != nil {
			return err
		}
	}
	if err := revoke(filepath.Dir(path)); err != nil {
		return err
	}
	if err := service.Delete(); err != nil {
		return err
	}
	// The process may release the image shortly after reporting Stopped.
	for i := 0; i < 30; i++ {
		err = os.Remove(path)
		if !errors.Is(err, windows.ERROR_SHARING_VIOLATION) && !errors.Is(err, windows.ERROR_ACCESS_DENIED) {
			break
		}
		time.Sleep(100 * time.Millisecond)
	}
	if err != nil {
		return err
	}
	return os.Remove(filepath.Dir(path))
}
