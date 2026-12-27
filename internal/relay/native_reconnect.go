package relay

import "regexp"

// ATOL 10.10.9.0 LIBFPTR_ERROR_NO_CONNECTION (2), PORT_NOT_AVAILABLE (4),
// DEVICE_NOT_FOUND (107), CONNECTION_LOST (241). Do not treat PORT_BUSY,
// a closed session, or a semantic mismatch as permission to poll a new device.
var unavailableRead = regexp.MustCompile(`^(usb_open|deviceInfo|fnInfo|deviceStatus|shiftStatus|fnStatus|registration|receipt_state|journal_mismatch|fn_summary|fn_tags|last_journal|recovery)_(2|4|107|241)$`)

const maxReconnects = 30

func (s *nativeSession) linkTrial() bool {
	return s.mode == "usb" || s.mode == "power"
}

func readUnavailable(why string) bool {
	return unavailableRead.MatchString(why)
}

func lostDuringCall(why string) bool {
	switch why {
	case "process_json_2", "process_json_4", "process_json_107", "process_json_241":
		return true
	}
	// The receipt can already be in the FN when a later read fails.
	return readUnavailable(why)
}

func (l *nativeLedger) callInterrupted(why string) bool {
	return (l.lastStep == "calling" || l.lastStep == "returned") && lostDuringCall(why)
}

func (l *nativeLedger) recordOutage(e nativeEntry) bool {
	if e.Step == "link_lost" {
		return l.callInterrupted(e.Error)
	}
	if !l.recovering() || !readUnavailable(e.Error) || l.retries >= maxReconnects {
		return false
	}
	l.retries++
	return true
}

// Never pass the original task into the retry loop. A failed submit is
// acknowledged as waiting. Only a separate result poll can reach this loop.
func (s *nativeSession) invokeDocument(j nativeJob, record func(nativeAnswer) bool) nativeAnswer {
	if !s.linkTrial() || j.Action != "recover" || j.Index != 1 || j.Task != nil || j.ID != s.pending {
		return s.invoke(j, record)
	}
	for {
		a := s.invoke(j, nil)
		if !readUnavailable(a.Error) || s.retries >= maxReconnects || s.waitReconnect == nil {
			return a
		}
		if !s.save("reconnect", j.ID, a) || !s.waitReconnect() {
			return a
		}
	}
}
