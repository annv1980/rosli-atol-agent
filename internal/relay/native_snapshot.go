package relay

import (
	"fmt"
	"regexp"
	"strings"
)

// Internal interface implemented by the unmodified ATOL Go binding adapter.
// Tests supply synthetic facts. Standalone binaries only use the official DLL.
type nativeDevice interface {
	emulatorRecords
	call(object, func()) (object, int)
	receiptType() (int, int)
	find(string) (int, int)
	recoverFD(int) (object, int)
}

type nativeTarget struct{ Serial, Tag string }

type nativeSnapshot struct {
	data                        object
	fn, reg                     string
	opened                      bool
	last, shift, count, receipt int
}

var nativeReg = regexp.MustCompile("^[0-9]{16}$")
var nativeSign = regexp.MustCompile("^[0-9]{1,10}$")

func (t nativeTarget) inspect(d nativeDevice) (nativeSnapshot, string) {
	s := nativeSnapshot{data: object{}}
	if !serialPattern.MatchString(t.Serial) || t.Tag == "" {
		return s, "target"
	}
	for _, field := range []string{"deviceInfo", "fnInfo", "deviceStatus", "shiftStatus", "fnStatus"} {
		data, code := d.call(object{"type": "get" + strings.ToUpper(field[:1]) + field[1:]}, nil)
		if code != 0 {
			return s, fmt.Sprintf("%s_%d", field, code)
		}
		v, ok := data[field].(object)
		if !ok {
			return s, "missing_" + field
		}
		switch field {
		case "deviceInfo":
			if v["serial"] != t.Serial {
				return s, "serial_mismatch"
			}
		case "fnInfo":
			if !emulatorMatches(v, t.Tag) {
				return s, "emulator_mismatch"
			}
			s.fn = v["serial"].(string)
		case "deviceStatus":
			if v["fnPresent"] != true || v["fnFiscal"] != true || v["paperPresent"] != true || v["coverOpened"] != false || v["blocked"] != false {
				return s, "device_not_ready"
			}
		case "shiftStatus":
			if !nonnegativeInteger(v["number"]) || v["state"] != "closed" && v["state"] != "opened" {
				return s, "shift_unknown"
			}
			s.shift = int(v["number"].(float64))
			s.opened = v["state"] == "opened"
		case "fnStatus":
			if !nonnegativeInteger(v["fiscalDocumentNumber"]) || !nonnegativeInteger(v["fiscalReceiptNumber"]) {
				return s, "fn_unknown"
			}
			s.last = int(v["fiscalDocumentNumber"].(float64))
			s.count = int(v["fiscalReceiptNumber"].(float64))
			if s.last == 0 {
				return s, "missing_fd"
			}
		}
		s.data[field] = queryFields(field, v)
	}
	reg, code := d.call(object{"type": "getRegistrationInfo"}, nil)
	if code != 0 {
		return s, fmt.Sprintf("registration_%d", code)
	}
	if !offlineTraining(reg) {
		return s, "online_or_foreign"
	}
	device, _ := reg["device"].(object)
	s.reg, _ = device["registrationNumber"].(string)
	if !nativeReg.MatchString(s.reg) {
		return s, "registration_number"
	}
	registration, f := registrationFields(reg)
	if f != nil {
		return s, "registration_invalid"
	}
	delete(registration["device"].(object), "paymentsPlace")
	delete(registration["organization"].(object), "paymentsAddress")
	s.data["registration"] = registration
	s.receipt, code = d.receiptType()
	if code != 0 {
		return s, fmt.Sprintf("receipt_state_%d", code)
	}
	return s, ""
}

func (s nativeSnapshot) idle() object {
	// One synchronous worker. The caller has already checked that its
	// journal has no outstanding dispatch and that the register is idle.
	s.data["deviceId"] = benchDevice
	s.data["device"] = object{"id": benchDevice, "isActive": true}
	s.data["queueStatus"] = object{"number": 0, "isBlocked": false}
	return s.data
}

// Expected FN counter after each document in this four-command trial.
// Before opening, the register may still show the previous shift's count.
var trialReceiptCounts = [...]int{0, 1, 2, 2}

func (s nativeSnapshot) matches(base, shift, index int) bool {
	if index < 0 || index > 4 || base <= 0 || s.last != base+index || s.receipt != 0 {
		return false
	}
	if index == 0 {
		return !s.opened && shift == s.shift+1
	}
	if s.shift != shift || s.opened != (index < 4) {
		return false
	}
	return s.count == trialReceiptCounts[index-1]
}

func atolGUID(id string) string { return "{" + strings.ToUpper(id) + "}" }
