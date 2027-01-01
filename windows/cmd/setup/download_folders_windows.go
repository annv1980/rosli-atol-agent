package main

import (
	"os"
	"path/filepath"
	"syscall"
	"unsafe"
)

func downloadDirectories() []string {
	var dirs []string
	// SHGetKnownFolderPath respects Windows Downloads redirection/localization.
	// https://learn.microsoft.com/windows/win32/api/shlobj_core/nf-shlobj_core-shgetknownfolderpath
	id := syscall.GUID{Data1: 0x374de290, Data2: 0x123f, Data3: 0x4565, Data4: [8]byte{0x91, 0x64, 0x39, 0xc4, 0x92, 0x5e, 0x46, 0x7b}}
	var result *uint16
	code, _, _ := syscall.NewLazyDLL("shell32.dll").NewProc("SHGetKnownFolderPath").Call(uintptr(unsafe.Pointer(&id)), 0, 0, uintptr(unsafe.Pointer(&result)))
	if result != nil {
		defer syscall.NewLazyDLL("ole32.dll").NewProc("CoTaskMemFree").Call(uintptr(unsafe.Pointer(result)))
		if code == 0 {
			var units []uint16
			for offset := uintptr(0); offset < 32768; offset++ {
				ch := *(*uint16)(unsafe.Add(unsafe.Pointer(result), offset*2))
				if ch == 0 {
					dirs = append(dirs, syscall.UTF16ToString(units))
					break
				}
				units = append(units, ch)
			}
		}
	}
	if home := os.Getenv("USERPROFILE"); home != "" {
		dirs = append(dirs, filepath.Join(home, "Downloads"))
	}
	if exe, err := os.Executable(); err == nil {
		dirs = append(dirs, filepath.Dir(exe))
	}
	return dirs
}
