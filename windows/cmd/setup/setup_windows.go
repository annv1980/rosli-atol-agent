package main

import (
	"context"
	"errors"
	"os/exec"
	"strings"

	"github.com/annv1980/rosli-atol-agent/windows/internal/agent"
	"golang.org/x/sys/windows"
)

func configureInstallation(p installationPayload) error {
	if !agent.SelectEnvironment(p.Environment) || !strings.HasPrefix(agent.Package, "EXAMPLE-PACKAGE/atol-service-v1/") {
		return invalidPackage
	}
	// This is the elevated process. Paint before even resolving the installation.
	if !startProgress(connectingPage) {
		return unconfirmed
	}
	setup := installer{
		status: displayStage, devices: deviceSlots{read: readSerial, saved: savedDevice, change: switchDevice},
		cloud: agent.NewCloud(), manageService: manageInstalledService,
		prepareDriver: prepareDriver, identify: identifyUSB,
		confirmTransition: confirmTransition, install: install, installedAccess: accessForSetup(p),
	}
	return setup.run(context.Background(), p.ID, p.Secret)
}

func prepareDriver(newConnection bool) error {
	root, err := windows.KnownFolderPath(windows.FOLDERID_ProgramFiles, 0)
	if err != nil {
		return driverRoot
	}
	path := agent.DriverPath(root)
	d := driverSetup{
		status:  displayStage,
		consent: showPage,
		verify:  func() error { return agent.VerifyDriver(path) },
		download: func(target string) error {
			return prepareSetup(target, downloadDirectories(), installerHash, downloadInstaller, awaitBrowserDownload)
		},
		execute: func(target string) error {
			if !hasHash(target, installerHash) {
				return errors.New("ATOL installer mismatch")
			}
			return exec.Command(target, "/S", "/AcceptLicense").Run()
		},
	}
	return d.prepare(root, newConnection)
}
