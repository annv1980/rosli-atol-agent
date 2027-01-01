package main

import (
	"errors"

	"github.com/annv1980/rosli-atol-agent/windows/internal/agent"
	"golang.org/x/sys/windows"
)

func connectedAtol() string {
	set, err := windows.SetupDiGetClassDevsEx(nil, "USB", 0, windows.DIGCF_ALLCLASSES|windows.DIGCF_PRESENT, 0, "")
	if err != nil {
		return ""
	}
	defer set.Close()
	var ids []string
	for i := 0; ; i++ {
		device, err := set.EnumDeviceInfo(i)
		if errors.Is(err, windows.ERROR_NO_MORE_ITEMS) {
			return singleAtolParent(ids)
		}
		if err != nil {
			return ""
		}
		id, err := set.DeviceInstanceID(device)
		if err != nil {
			return ""
		}
		ids = append(ids, id)
	}
}

func identifyUSB(expected string) (string, string) {
	return verifyUSB(expected, connectedAtol, agent.Identify)
}
