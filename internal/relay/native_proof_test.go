package relay

import (
	"bytes"
	"encoding/json"
	"os"
	"testing"
)

func TestNativeRepeatedClosureResult(t *testing.T) {
	d := &simulatedUSB{code: 199}
	s := testNative(t, d, t.TempDir()+"/test")
	r := &relay{}
	for i := range trainingKinds {
		s.process(r, []command{trialCommand(i)})
		s.process(r, []command{nativePoll(i)})
		if s.err != "" || len(r.pending) != 1 {
			t.Fatal("cycle", i, s.err)
		}
	}
	first, _ := json.Marshal(r.pending)
	invoke := s.invoke
	s.invoke = func(nativeJob, func(nativeAnswer) bool) nativeAnswer {
		t.Fatal("replaying a saved result must not access the DLL")
		return nativeAnswer{}
	}
	s.process(r, []command{nativePoll(3)})
	second, _ := json.Marshal(r.pending)
	if !bytes.Equal(first, second) || s.stopped || s.err != "" {
		t.Fatal("lost final reply", s.err)
	}
	for _, c := range []command{nativePoll(2), trialCommand(3), {Action: "state", Device: benchDevice, ID: trialCommand(3).ID}} {
		if s.response(c) != nil {
			t.Fatal("accepted another command after closing")
		}
	}
	s.invoke = invoke
	s.process(r, nil)
	if !s.stopped || s.err != "" || len(d.docs) != 4 {
		t.Fatal("closure not confirmed")
	}
}

func TestNativeWrongCountCannotConfirmClosure(t *testing.T) {
	d := &simulatedUSB{code: 199}
	path := t.TempDir() + "/test"
	s := testNative(t, d, path)
	for i := 0; i < 3; i++ {
		if s.response(trialCommand(i)) == nil {
			t.Fatal("setup", i)
		}
	}
	wrong := nativeSnapshot{last: 46, shift: 4, count: 1}
	if wrong.matches(42, 4, 4) {
		t.Error("device snapshot accepted closure with one receipt")
	}
	invoke := s.invoke
	s.invoke = func(j nativeJob, record func(nativeAnswer) bool) nativeAnswer {
		a := invoke(j, record)
		a.Count = 1
		return a
	}
	if s.response(trialCommand(3)) != nil || s.err != "ledger" {
		t.Error("parent trusted mismatched worker count")
	}
	restart := testNative(t, d, path)
	if restart == nil || restart.pending != trialCommand(3).ID || restart.response(trialCommand(3)) != nil || len(d.docs) != 4 {
		t.Fatal("lost original closure intent")
	}
}

func TestNativeRejectsIncompleteEvidenceOnRestart(t *testing.T) {
	path := t.TempDir() + "/test"
	s, d := interruptSale(t, path, "usb", "process_json_241", true)
	if s.response(nativePoll(1)) == nil || testNative(t, d, path) == nil {
		t.Fatal("valid recovery rejected")
	}
	raw, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	for name, edit := range map[string][2]string{
		"missing_return":        {`"Step":"returned"`, `"Step":"detached"`},
		"missing_recovery_flag": {`"recovered":true`, ``},
		"wrong_recovery_flag":   {`"recovered":true`, `"recovered":false`},
		"wrong_opening_count":   {`"FD":43,"Shift":4,"Count":0`, `"FD":43,"Shift":4,"Count":1`},
		"missing_zero_field":    {`"Count":0,`, ""},
		"duplicate_counter":     {`"Count":0`, `"Count":1,"Count":0`},
	} {
		t.Run(name, func(t *testing.T) {
			changed := bytes.Replace(raw, []byte(edit[0]), []byte(edit[1]), 1)
			if bytes.Equal(raw, changed) {
				t.Fatal("test did not change the ledger")
			}
			if err := os.WriteFile(path, changed, 0600); err != nil {
				t.Fatal(err)
			}
			if testNative(t, d, path) != nil {
				t.Fatal("accepted damaged ledger")
			}
		})
	}
}

func TestNativeBuildsOneDocumentWithoutChangingTheCommand(t *testing.T) {
	c := trialCommand(1)
	original := bytes.Replace(c.Request.Tasks[0], []byte(`"total":1`), []byte(`"total":9,"total":1`), 1)
	c.Request.Tasks[0] = bytes.Clone(original)
	job := nativeJob{Task: &c, ID: c.ID, Index: 1}
	for range 2 {
		doc := job.document()
		if doc == nil || doc["total"] != float64(1) || len(doc["items"].([]any)) != 2 || len(doc["customParameters"].([]object)) != 1 {
			t.Fatal("non-canonical receipt or duplicated UUID")
		}
		if !bytes.Equal(c.Request.Tasks[0], original) {
			t.Fatal("input modified")
		}
	}
}

func TestNativeWorkerRequiresTheCurrentReservation(t *testing.T) {
	path := t.TempDir() + "/test"
	s := testNative(t, &simulatedUSB{code: 199}, path)
	if s.response(trialCommand(0)) == nil {
		t.Fatal("opening")
	}
	c := trialCommand(1)
	write := nativeJob{Action: "submit", Index: 1, ID: c.ID, Task: &c, Base: s.base, Shift: s.shift}
	read := write
	read.Action, read.Task = "recover", nil
	for _, step := range []string{"intent", "calling", "resume", "recover"} {
		if !s.save(step, c.ID, nativeAnswer{}) {
			t.Fatal(step)
		}
		if authorizedJob(path, s.trial, s.mode, write) != (step == "intent") ||
			authorizedJob(path, s.trial, s.mode, read) != (step == "recover") ||
			authorizedJob(path, s.trial, "probe", write) {
			t.Fatal("unexpected permission at", step)
		}
	}
	read.Task = &c
	if authorizedJob(path, s.trial, s.mode, read) {
		t.Fatal("recovery included an executable task")
	}
}
