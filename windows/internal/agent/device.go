package agent

import (
	"maps"
	"regexp"
	"slices"
	"strings"
	"time"
)

var fiscalNumber = regexp.MustCompile("^[0-9]{16}$")
var registrationINN = regexp.MustCompile("^[0-9]{10}([0-9]{2})?$")

// No server supplied scripts, driver paths or operation names.
type driver interface {
	call(object, *time.Time) (object, int)
	receiptClosed() bool
}

// DT_RECEIPT_STATE and DT_STATUS use different enumerations. Both
// RT_CLOSED and DT_CLOSED are zero in SDK 10.10.9.0.
func registerIdle(receipt, document uint, available bool) bool {
	return available && receipt == 0 && document == 0
}

func readDevice(d driver, expected, id string, full bool) (object, string) {
	out := object{"deviceId": id, "device": object{"id": id, "isActive": true}}
	for _, name := range []string{"deviceInfo", "deviceStatus", "fnInfo", "shiftStatus", "fnStatus"} {
		raw, code := d.call(object{"type": "get" + strings.ToUpper(name[:1]) + name[1:]}, nil)
		v, ok := raw[name].(object)
		if !ok || code != 0 {
			return nil, "unavailable"
		}
		out[name] = queryFields(name, v)
		if name == "deviceInfo" {
			s, _ := v["serial"].(string)
			if !serial.MatchString(s) || expected != "" && s != expected {
				return nil, "wrong_device"
			}
			if !full {
				return out, ""
			}
		}
	}
	raw, code := d.call(object{"type": "getRegistrationInfo"}, nil)
	reg, err := registrationFields(raw)
	if code != 0 || err != nil {
		return nil, "registration_timeout"
	}
	out["registration"] = reg
	// No WebRequests queue exists here. Never infer an idle register merely
	// from the fact that our worker processes a single command at a time.
	out["queueStatus"] = object{"number": 0, "isBlocked": !d.receiptClosed()}
	return out, ""
}

func (c Command) validDocument(expected string) bool {
	if c.Model != nil || !uuid.MatchString(c.ID) || c.Request == nil || c.Request.UUID != c.ID || len(c.Request.Tasks) != 1 || c.Expires == nil || !c.Expires.After(time.Now()) {
		return false
	}
	doc := c.Request.Tasks[0]
	typ, _ := doc["type"].(string)
	items, _ := doc["items"].([]any)
	if typ == "nonFiscal" {
		if c.Action != "test_print" || c.Serial != expected || len(items) == 0 || len(doc) != 2 {
			return false
		}
		for _, i := range items {
			if v, ok := i.(object); !ok || v["type"] != "text" {
				return false
			}
		}
		return true
	}
	if c.Action != "submit" || c.Guard == nil || !fiscalNumber.MatchString(c.Guard.FN) || !fiscalNumber.MatchString(c.Guard.Registration) {
		return false
	}
	if (typ == "printFnDocument") != (c.Guard.CopyDigest != "") || (typ == "sellCorrection") != (c.Correction != nil) {
		return false
	}
	switch typ {
	case "sell", "sellReturn":
		if len(items) == 0 {
			return false
		}
		for _, i := range items {
			if v, ok := i.(object); !ok || v["type"] != "position" {
				return false
			}
		}
	case "printFnDocument":
		return copyNumber(doc) > 0 && key.MatchString(c.Guard.CopyDigest) && c.Guard.FD != nil && c.Guard.Shift != nil
	case "openShift", "closeShift", "sellCorrection":
		if doc["items"] != nil {
			return false
		}
	default:
		return false
	}
	for k := range doc {
		switch k {
		case "type", "electronically", "ignoreNonFiscalPrintErrors", "taxationType", "operator", "items", "payments", "total", "fiscalDocumentNumber", "correctionType", "correctionBaseDate", "taxes":
		default:
			return false
		}
	}
	return true
}

func (c Command) matches(a object, expected string) bool {
	if a["deviceId"] != c.Device || a["deviceInfo"].(object)["serial"] != expected || a["queueStatus"].(object)["isBlocked"] != false {
		return false
	}
	status := a["deviceStatus"].(object)
	if status["fnFiscal"] != true || status["fnPresent"] != true || status["paperPresent"] != true || status["blocked"] != false || status["coverOpened"] != false {
		return false
	}
	g := c.Guard
	fn := a["fnInfo"].(object)
	reg := a["registration"].(object)
	if fn["serial"] != g.FN || reg["device"].(object)["registrationNumber"] != g.Registration {
		return false
	}
	shift := a["shiftStatus"].(object)
	if g.Shift == nil || g.FD == nil || shift["number"] != float64(*g.Shift) || a["fnStatus"].(object)["fiscalDocumentNumber"] != float64(*g.FD) {
		return false
	}
	doc := c.Request.Tasks[0]
	switch doc["type"] {
	case "printFnDocument":
		return true
	case "sellCorrection":
		x := c.Correction
		return shift["state"] == "opened" && x.Serial == expected && x.FN == g.FN && x.Shift == *g.Shift && x.FD == *g.FD
	}
	// Match AtolFiscalDeviceState for ordinary receipts and shifts. The
	// register must still report a valid INN, not necessarily our own.
	warnings, _ := fn["warnings"].(object)
	org := reg["organization"].(object)
	inn, _ := org["vatin"].(string)
	taxes, _ := org["taxationTypes"].([]any)
	if warnings["memoryOverflow"] == true || !registrationINN.MatchString(strings.Trim(inn, " ")) || len(taxes) == 0 {
		return false
	}
	// Shift tasks carry no taxationType. For a receipt the requested system
	// must still be among those reported by the register at the second read.
	switch doc["type"] {
	case "openShift":
		return shift["state"] == "closed"
	case "closeShift":
		return shift["state"] == "opened" || shift["state"] == "expired"
	case "sell", "sellReturn":
		return shift["state"] == "opened" && slices.Contains(taxes, doc["taxationType"])
	}
	return false
}

// Only the two reads paired by the child use the compact native queries.
// Diagnostics, replay, copies and recovery continue to use their own paths.
func (c Command) readDevice(d driver, expected string, full bool) (object, string) {
	if full && (c.Action == "state" && c.DocumentID != "" || c.paired) {
		if native, ok := d.(interface {
			fiscalState(string, string, bool) (object, string)
		}); ok {
			// Only the matching child with a durable intent can reach this second sale read.
			saleCheck := c.paired && c.Action == "submit" && c.Request != nil &&
				len(c.Request.Tasks) == 1 && c.Request.Tasks[0]["type"] == "sell"
			return native.fiscalState(expected, c.Device, !saleCheck)
		}
	}
	return readDevice(d, expected, c.Device, full)
}

func perform(d driver, expected string, c Command) Reply {
	failure := func(reason string) Reply { return Reply{ID: c.ID, Error: reason} }
	if c.Action == "inventory" || c.Action == "state" || c.Action == "identify" {
		data, reason := c.readDevice(d, expected, c.Action == "state")
		if reason == "" {
			addOFDStatus(d, c, expected, data)
		}
		// During activation the service verifies readiness again after the
		// installer has released its own USB handle and received consent.
		if c.Action == "identify" && reason == "" && !d.receiptClosed() {
			return failure("unavailable")
		}
		if c.Action == "state" && c.CopyFD > 0 && reason == "" {
			if digest := copyArchive(d, data, c.CopyFD, expected, c.Device); digest != "" {
				data["service_copy_digest"] = digest
			}
		}
		return Reply{ID: c.ID, Data: data, Error: reason}
	}
	if !c.validDocument(expected) {
		return failure("invalid_response")
	}
	state, reason := c.readDevice(d, expected, c.Action == "submit")
	if reason != "" {
		return failure(reason)
	}
	if (c.Action == "submit" && !c.matches(state, expected)) || (c.Action == "test_print" && !d.receiptClosed()) {
		return failure("invalid_response")
	}
	doc := maps.Clone(c.Request.Tasks[0])
	if fd := copyNumber(doc); fd != 0 && copyArchive(d, state, fd, expected, c.Device) != c.Guard.CopyDigest {
		return failure("invalid_response")
	}
	if doc["type"] == "sell" || doc["type"] == "sellReturn" {
		doc["customParameters"] = []object{{"id": 100, "value": "{" + strings.ToUpper(c.ID) + "}"}}
	}
	if !c.Expires.After(time.Now()) {
		return failure("invalid_response")
	}
	result, code := d.call(doc, c.Expires)
	if code != 0 {
		if code < 1 || code > 65535 || c.Action == "test_print" {
			return unknown(c.ID)
		}
		return driverFailure(c.ID, code)
	}
	if c.Action == "test_print" {
		if id, present := result["uuid"]; present && id != c.ID {
			return unknown(c.ID)
		}
		if _, fiscal := result["fiscalParams"]; fiscal || len(result) == 0 {
			return unknown(c.ID)
		}
		if _, errResult := result["error"]; errResult {
			return unknown(c.ID)
		}
		if status, supplied := result["status"]; supplied && status != "ready" {
			return unknown(c.ID)
		}
		if warnings, ok := result["warnings"].(object); ok && warnings["notPrinted"] == true {
			return unknown(c.ID)
		}
	} else if doc["type"] == "printFnDocument" {
		// The driver normally supplies no task UUID. Never relabel a
		// contradictory reply with the local copy's UUID.
		if id, present := result["uuid"]; present && id != c.ID {
			return unknown(c.ID)
		}
	} else if c.Action == "submit" {
		p, _ := result["fiscalParams"].(object)
		if p["fnNumber"] != c.Guard.FN || p["registrationNumber"] != c.Guard.Registration ||
			p["fiscalDocumentNumber"] != float64(*c.Guard.FD+1) {
			return unknown(c.ID)
		}
	}
	task, err := completedTask(result)
	if err != nil {
		return unknown(c.ID)
	}
	return Reply{ID: c.ID, Data: object{"uuid": c.ID, "results": []object{task}}}
}

func driverFailure(id string, code int) Reply {
	return Reply{ID: id, Data: object{"uuid": id, "results": []object{{"status": "error", "error": object{"code": code}}}}}
}
