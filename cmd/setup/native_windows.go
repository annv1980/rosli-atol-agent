//go:build atol_native

package main

import (
	"errors"
	"os"
	"path/filepath"

	"github.com/annv1980/rosli-atol-agent/internal/hardware"
	"golang.org/x/sys/windows/svc/mgr"
)

var installationAccess hardware.Access

func linkAndInstall(install func() error) error {
	access, err := hardware.ReadNativeTicket(os.Stdin)
	if err != nil {
		return err
	}
	installationAccess = access
	return install()
}

func provision(service *mgr.Service, dir string) error {
	return prepareAccess(service, dir, installationAccess)
}

func revoke(dir string) error {
	for _, name := range []string{hardware.AccessFile, hardware.ResultFile} {
		if err := os.Remove(filepath.Join(dir, name)); err != nil && !errors.Is(err, os.ErrNotExist) {
			return err
		}
	}
	return nil
}
