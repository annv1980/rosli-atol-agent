package main

import (
	"regexp"
	"strings"
)

// A composite device exposes multiple interface nodes. Count only its
// physical parent. VID identifies a candidate, never the register serial.
var atolParent = regexp.MustCompile("^USB\\\\VID_2912&PID_[0-9A-F]{4}\\\\[^\\\\]+$")

func singleAtolParent(devices []string) string {
	var only string
	for _, id := range devices {
		id = strings.ToUpper(id)
		if atolParent.MatchString(id) {
			if only != "" && only != id {
				return ""
			}
			only = id
		}
	}
	return only
}

// The current driver uses automatic USB selection. Until addressable USB
// has been verified, no installation may choose among multiple parents.
func verifyUSB(expected string, current func() string, identify func(string) (string, string)) (string, string) {
	before := current()
	if before == "" {
		return "", "usb_ambiguous"
	}
	serial, reason := identify(expected)
	if reason != "" {
		return "", reason
	}
	if current() != before || serial == "" || expected != "" && serial != expected {
		return "", "wrong_device"
	}
	return serial, ""
}
