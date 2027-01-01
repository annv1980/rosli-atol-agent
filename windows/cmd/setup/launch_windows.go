package main

import (
	"fmt"
	"os"
	"syscall"
	"unsafe"
)

type launchStage int

const (
	locateExecutable launchStage = iota
	readParameters
	requestElevation
)

// The caller selects its own UI. Keep the existing cause for the
// WebRequests installer, which presents the original error.
type launchFailure struct {
	stage launchStage
	error
}

func run() error {
	exe, err := os.Executable()
	if err != nil {
		return launchFailure{locateExecutable, err}
	}
	installation, err := readInstallationPayload(exe)
	if err != nil {
		return launchFailure{readParameters, err}
	}
	admin, _, _ := syscall.NewLazyDLL("shell32.dll").NewProc("IsUserAnAdmin").Call()
	if admin == 0 {
		verb, _ := syscall.UTF16PtrFromString("runas")
		file, _ := syscall.UTF16PtrFromString(exe)
		result, _, _ := syscall.NewLazyDLL("shell32.dll").NewProc("ShellExecuteW").Call(0, uintptr(unsafe.Pointer(verb)), uintptr(unsafe.Pointer(file)), 0, 0, 1)
		if result <= 32 {
			return launchFailure{requestElevation, fmt.Errorf("Windows не разрешила установку. Запустите файл снова и подтвердите запрос администратора.")}
		}
		return nil
	}
	return configureInstallation(installation)
}
