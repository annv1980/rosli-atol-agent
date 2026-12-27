package relay

import (
	"os"
	"testing"
)

func TestNativeDetachedChildMayOnlyRecoverSameReceipt(t *testing.T) {
	for _, issued := range []bool{false, true} {
		d := &simulatedUSB{code: 199}
		path := t.TempDir() + "/test"
		s := testNative(t, d, path)
		if s.response(trialCommand(0)) == nil {
			t.Fatal("opening")
		}
		original := s.invoke
		s.invoke = func(j nativeJob, record func(nativeAnswer) bool) nativeAnswer {
			if issued {
				if a := original(j, record); a.Error != "" {
					t.Fatal(a.Error)
				}
			}
			return nativeAnswer{Error: "disconnected", PID: 12, WorkerExit: 89}
		}
		if s.response(trialCommand(1)) == nil {
			t.Fatal("lost worker")
		}
		s = testNative(t, d, path)
		if !s.save("resume", s.pending, nativeAnswer{}) || s.append("calling", s.pending, nativeAnswer{}) {
			t.Fatal("still armed")
		}
		if s.response(trialCommand(1)) != nil || s.response(nativePoll(2)) != nil {
			t.Fatal("foreign command accepted")
		}
		if (s.response(nativePoll(1)) != nil) != issued {
			t.Fatal("false outcome")
		}
		if issued && (len(d.docs) != 2 || d.reads != 1) || !issued && (len(d.docs) != 1 || !s.stopped) {
			t.Fatal("wrong number of writes")
		}
	}
}

func TestNativeSavedResultNeedsNoDriver(t *testing.T) {
	d := &simulatedUSB{code: 199}
	path := t.TempDir() + "/test"
	s := testNative(t, d, path)
	s.mode = "saved"
	code := 0
	s.exit = func(c int) { code = c }
	if s.response(trialCommand(0)) == nil || s.response(trialCommand(1)) == nil || code != 88 {
		t.Fatal("no durable result")
	}
	s = testNative(t, d, path)
	s.invoke = func(nativeJob, func(nativeAnswer) bool) nativeAnswer {
		t.Fatal("unexpected USB access")
		return nativeAnswer{}
	}
	if s.response(nativePoll(1)) == nil || len(d.docs) != 2 {
		t.Fatal("missing saved result")
	}
}

func TestNativeLedgerRejectsWrongTrialAndReplay(t *testing.T) {
	d := &simulatedUSB{code: 199}
	path := t.TempDir() + "/test"
	s := testNative(t, d, path)
	if s.response(trialCommand(0)) == nil {
		t.Fatal("opening")
	}
	if s.append("intent", trialCommand(0).ID, nativeAnswer{}) {
		t.Fatal("reused UUID")
	}
	f, e := os.Open(path)
	if e != nil {
		t.Fatal(e)
	}
	defer f.Close()
	if other, _ := readNativeLedger(f, trialCommand(3).ID); other != nil {
		t.Fatal("foreign trial")
	}
	s.stop(nativeAnswer{Error: "fn_document_503"})
	s = testNative(t, d, path)
	if !s.stopped || s.response(trialCommand(1)) != nil || len(d.docs) != 1 {
		t.Fatal("permanent stop lost")
	}
}
