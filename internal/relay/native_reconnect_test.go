package relay

import (
	"bytes"
	"os"
	"testing"
)

func interruptSale(t *testing.T, path, mode, reason string, issued bool) (*nativeSession, *simulatedUSB) {
	t.Helper()
	d := &simulatedUSB{code: 199}
	s := testNative(t, d, path)
	s.mode = mode
	if s.response(trialCommand(0)) == nil {
		t.Fatal("opening")
	}
	original := s.invoke
	s.invoke = func(j nativeJob, record func(nativeAnswer) bool) nativeAnswer {
		if j.Action != "submit" || j.Index != 1 || j.Task == nil || !record(nativeAnswer{Event: "calling"}) {
			t.Fatal("invalid submit")
		}
		if issued {
			d.docs = append(d.docs, j.document())
		}
		return nativeAnswer{Error: reason}
	}
	reply := s.response(trialCommand(1))
	if reply == nil || reply["results"].([]object)[0]["status"] != "wait" || s.lastStep != "link_lost" || s.pending != trialCommand(1).ID {
		t.Fatal("lost original command", s.err)
	}
	s.invoke = original
	return s, d
}

func TestNativeLinkLossNoResubmitAfterRestart(t *testing.T) {
	for _, mode := range []string{"usb", "power"} {
		t.Run(mode, func(t *testing.T) {
			path := t.TempDir() + "/test"
			_, d := interruptSale(t, path, mode, "process_json_241", true)
			s := testNative(t, d, path)
			s.mode = mode
			if !s.save("resume", s.pending, nativeAnswer{}) || s.response(trialCommand(1)) != nil || s.response(nativePoll(2)) != nil {
				t.Fatal("replay or foreign command")
			}
			read := s.invoke
			s.waitReconnect = func() bool { return true }
			unavailable := []string{"usb_open_107", "usb_open_4", "deviceInfo_2", "fn_tags_241"}
			s.invoke = func(j nativeJob, record func(nativeAnswer) bool) nativeAnswer {
				if j.Action != "recover" || j.Task != nil || j.ID != trialCommand(1).ID || j.Index != 1 || record != nil {
					t.Fatal("not an isolated read")
				}
				if s.retries < len(unavailable) {
					return nativeAnswer{Error: unavailable[s.retries]}
				}
				return read(j, record)
			}
			if s.response(nativePoll(1)) == nil || s.response(nativePoll(1)) == nil || d.reads != 1 || len(d.docs) != 2 || s.retries != len(unavailable) {
				t.Fatal("reconciliation failed", s.err)
			}
			s = testNative(t, d, path)
			for _, i := range []int{2, 3} {
				if s.response(trialCommand(i)) == nil || s.response(nativePoll(i)) == nil {
					t.Fatal("cycle blocked", s.err)
				}
			}
			s.process(&relay{}, nil)
			body, _ := os.ReadFile(path)
			if !s.stopped || s.err != "" || len(d.docs) != 4 || bytes.Count(body, []byte(`"Step":"intent"`)) != 4 ||
				bytes.Count(body, []byte(`"Step":"link_lost"`)) != 1 || bytes.Contains(body, []byte("private")) || bytes.Contains(body, []byte("ТЕСТ")) {
				t.Fatal("duplicate or unsafe journal")
			}
		})
	}
}

func TestNativeReconnectionCannotTurnUnknownIntoProof(t *testing.T) {
	for _, reason := range []string{"absent", "open", "wrong_uuid", "serial_mismatch", "emulator_mismatch", "usb_open_3", "usb_open_107x", "device_not_ready", "recovery_changed", "disconnected", "expired", "limit"} {
		t.Run(reason, func(t *testing.T) {
			path := t.TempDir() + "/test"
			s, d := interruptSale(t, path, "power", "deviceStatus_2", reason != "absent")
			want := len(d.docs)
			wait := 0
			s.waitReconnect = func() bool { wait++; return reason != "expired" }
			switch reason {
			case "absent":
			case "open":
				d.receipt = 1
			case "wrong_uuid":
				d.change = func(tags object) { delete(tags, "1084") }
			default:
				s.invoke = func(j nativeJob, _ func(nativeAnswer) bool) nativeAnswer {
					if j.Task != nil || j.Action != "recover" {
						t.Fatal("write")
					}
					if reason == "limit" || reason == "expired" {
						return nativeAnswer{Error: "usb_open_2"}
					}
					return nativeAnswer{Error: reason}
				}
			}
			if s.response(nativePoll(1)) != nil || !s.stopped || s.pending != trialCommand(1).ID || s.response(trialCommand(1)) != nil ||
				s.response(trialCommand(2)) != nil || !testNative(t, d, path).stopped || len(d.docs) != want || d.reads != 0 {
				t.Fatal("false confirmation")
			}
			if wait != map[string]int{"limit": maxReconnects, "expired": 1}[reason] {
				t.Fatal("incorrect wait", wait)
			}
		})
	}
}

func TestNativeOnlyRecoverLostSaleAfterCall(t *testing.T) {
	for _, mode := range []string{"usb", "power", "smooth"} {
		for _, cause := range []string{"process_json_2", "process_json_16", "usb_open_2", "process_json_3"} {
			d := &simulatedUSB{code: 199}
			s := testNative(t, d, t.TempDir()+"/test")
			s.mode = mode
			if s.response(trialCommand(0)) == nil {
				t.Fatal("open")
			}
			s.invoke = func(j nativeJob, record func(nativeAnswer) bool) nativeAnswer {
				if cause == "process_json_16" || cause == "process_json_3" || mode == "smooth" {
					record(nativeAnswer{Event: "calling"})
				}
				return nativeAnswer{Error: cause}
			}
			if s.response(trialCommand(1)) != nil || !s.stopped || s.err != cause || len(d.docs) != 1 {
				t.Fatal("ineligible loss", mode, cause)
			}
		}
	}
}

func TestTrialLedgerRequiresOriginalRegisterAndOrderedLoss(t *testing.T) {
	for _, field := range []string{"fnNumber", "registrationNumber"} {
		t.Run(field, func(t *testing.T) {
			path := t.TempDir() + "/test"
			s, d := interruptSale(t, path, "usb", "process_json_2", true)
			id := s.pending
			for _, step := range []string{"link_lost", "reconnect", "returned", "calling"} {
				a := nativeAnswer{}
				if step == "link_lost" || step == "reconnect" {
					a.Error = "fnInfo_2"
				}
				if s.append(step, id, a) {
					t.Fatal("out of order", step)
				}
			}
			read := s.invoke
			s.invoke = func(j nativeJob, record func(nativeAnswer) bool) nativeAnswer {
				a := read(j, record)
				if a.Error != "" {
					t.Fatal(a.Error)
				}
				a.Data["result"].(object)["fiscalParams"].(object)[field] = "9999999999999999"
				return a
			}
			if s.response(nativePoll(1)) != nil || s.err != "ledger" || testNative(t, d, path).pending != id || len(d.docs) != 2 {
				t.Fatal("device changed")
			}
		})
	}
}

func TestTrialRepeatedConnectionLossKeepsBudget(t *testing.T) {
	path := t.TempDir() + "/test"
	s, d := interruptSale(t, path, "power", "process_json_4", true)
	if !s.save("recover", s.pending, nativeAnswer{}) {
		t.Fatal("recover")
	}
	for i := 0; i < maxReconnects-1; i++ {
		if !s.save("reconnect", s.pending, nativeAnswer{Error: "usb_open_107"}) {
			t.Fatal(i)
		}
	}
	s = testNative(t, d, path)
	s.mode = "power"
	if !s.save("resume", s.pending, nativeAnswer{}) {
		t.Fatal("resume")
	}
	waits := 0
	s.waitReconnect = func() bool { waits++; return true }
	s.invoke = func(j nativeJob, _ func(nativeAnswer) bool) nativeAnswer {
		if j.Action != "recover" || j.Task != nil {
			t.Fatal("resubmit")
		}
		return nativeAnswer{Error: "deviceInfo_241"}
	}
	if s.response(nativePoll(1)) != nil || !s.stopped || waits != 1 || s.retries != maxReconnects {
		t.Fatal("budget reset")
	}
}
