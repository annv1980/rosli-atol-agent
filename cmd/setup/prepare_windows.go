//go:build atol_native

package main

import (
	"unsafe"

	"github.com/annv1980/rosli-atol-agent/internal/hardware"
	"golang.org/x/sys/windows"
	"golang.org/x/sys/windows/svc/mgr"
)

func prepareAccess(service *mgr.Service, dir string, access hardware.Access) error {
	kind := uint32(windows.SERVICE_SID_TYPE_UNRESTRICTED)
	if err := windows.ChangeServiceConfig2(service.Handle, windows.SERVICE_CONFIG_SERVICE_SID_INFO, (*byte)(unsafe.Pointer(&kind))); err != nil {
		return err
	}
	sid, _, _, err := windows.LookupSID("", `NT SERVICE\`+hardware.ServiceName)
	if err != nil {
		return err
	}
	return hardware.Prepare(dir, sid, access)
}
