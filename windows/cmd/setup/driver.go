package main

import (
	"errors"
	"os"
	"path/filepath"

	"github.com/annv1980/rosli-atol-agent/windows/internal/agent"
)

type driverSetup struct {
	status   stageDisplay
	consent  func(setupPage) bool
	verify   func() error
	download func(string) error
	execute  func(string) error
}

func (d driverSetup) missing() (bool, error) {
	err := d.verify()
	switch {
	case errors.Is(err, os.ErrNotExist):
		return true, nil
	case err == nil:
		return false, nil
	default:
		return false, differentDriver
	}
}

func (d driverSetup) prepare(root string, first bool) error {
	d.status.show(checkingPage)
	if missing, err := d.missing(); !missing {
		return err
	}
	license := driverPage
	if first {
		license = connectPage
	}
	if !d.consent(license) {
		return cancelled
	}
	d.status.show(checkingPage)
	tmp, err := os.MkdirTemp(root, agent.ServiceName+"-")
	if err != nil {
		return driverFolder
	}
	defer os.RemoveAll(tmp)
	setup := filepath.Join(tmp, "atol-setup.exe")
	if err := d.download(setup); err != nil {
		return downloadFailed
	}
	// A different installer may have finished during a long ATOL download.
	if missing, err := d.missing(); !missing {
		return err
	}
	if d.execute(setup) != nil || d.verify() != nil {
		return installUncertain
	}
	return nil
}
