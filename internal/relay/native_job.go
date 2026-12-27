package relay

import (
	"fmt"
	"os"
	"time"
)

// Only the lab's four canonical commands may cross the process boundary.
// A recovery job contains no task, even if a command was re-delivered.
type nativeJob struct {
	Action             string
	ID                 string
	Index, Base, Shift int
	Task               *command `json:",omitempty"`
}

type nativeAnswer struct {
	WorkerExit                                           int
	Event                                                string
	Error                                                string `json:",omitempty"`
	PID, FD, Shift, Count, Receipt, Journal, JournalCode int
	FNMatch                                              bool
	Data                                                 object `json:",omitempty"`
}

// Require the supervisor's synced reservation in the protected per-service
// file. A new process can never execute a second submit for that slot.
func authorizedJob(filePath, trial, mode string, j nativeJob) bool {
	if j.Action == "inspect" {
		return j.Task == nil
	}
	if mode == "probe" || j.Action != "submit" && j.Action != "recover" {
		return false
	}
	file, err := os.Open(filePath)
	if err != nil {
		return false
	}
	defer file.Close()
	l, _ := readNativeLedger(file, trial)
	if l == nil || l.stopped || l.pending == "" || l.pending != j.ID || l.index != j.Index || l.shift != j.Shift || l.base != j.Base {
		return false
	}
	if j.Action == "recover" {
		return j.Task == nil && l.recovering()
	}
	return j.Task != nil && l.lastStep == "intent"
}

func (j nativeJob) document() object {
	c := j.Task
	if c == nil || j.ID != c.ID {
		return nil
	}
	doc := trainingDocument(*c, j.Index, "")
	if doc == nil || !isTrainingReceipt(j.Index) {
		return doc
	}
	doc["items"] = append(doc["items"].([]any), object{"type": "userAttribute", "name": "Росли", "value": j.ID, "print": false})
	doc["customParameters"] = []object{{"id": 100, "value": atolGUID(j.ID)}}
	return doc
}

func (s nativeSnapshot) report() nativeAnswer {
	return nativeAnswer{FD: s.last, Shift: s.shift, Count: s.count, Receipt: s.receipt}
}

func (t nativeTarget) handle(d nativeDevice, j nativeJob, signal func(string)) (a nativeAnswer) {
	s, why := t.inspect(d)
	a = s.report()
	fail := func(why string) nativeAnswer { a.Error = why; return a }
	if why != "" {
		return fail(why)
	}
	if j.Action == "inspect" {
		if s.receipt != 0 || j.Base == 0 && s.opened || j.Base != 0 && !s.matches(j.Base, j.Shift, j.Index) {
			return fail("state_mismatch")
		}
		a.Data = s.idle()
		return a
	}
	if !uuidPattern.MatchString(j.ID) || j.Index < 0 || j.Index > 3 || j.Base <= 0 || j.Shift <= 0 {
		return fail("scope")
	}
	receipt := isTrainingReceipt(j.Index)
	var result object
	var code int
	switch j.Action {
	case "submit":
		doc := j.document()
		if doc == nil || !s.matches(j.Base, j.Shift, j.Index) {
			return fail("preflight_mismatch")
		}
		if receipt {
			if n, c := d.find(atolGUID(j.ID)); !journalConsistent(n, c, 0) {
				return fail(fmt.Sprintf("journal_precheck_%d", c))
			}
		}
		result, code = d.call(doc, func() { signal("calling") })
		if code != 0 {
			return fail(fmt.Sprintf("process_json_%d", code))
		}
		signal("returned")
	case "recover":
		if !receipt || j.Task != nil {
			return fail("read_only")
		}
	default:
		return fail("scope")
	}
	after, why := t.inspect(d)
	a = after.report()
	if why != "" {
		return fail(why)
	}
	if s.fn != after.fn || s.reg != after.reg || !after.matches(j.Base, j.Shift, j.Index+1) {
		return fail("unresolved_document")
	}
	var evidence nativeReceipt
	if receipt {
		a.Journal, a.JournalCode = d.find(atolGUID(j.ID))
		if !journalConsistent(a.Journal, a.JournalCode, after.last) {
			return fail(fmt.Sprintf("journal_mismatch_%d", a.JournalCode))
		}
		evidence, why = after.compareEmulator(d, j)
		if why != "" {
			return fail(why)
		}
		a.FNMatch = true
	}
	if j.Action == "recover" {
		result, code = d.recoverFD(after.last)
		if code != 0 {
			return fail(fmt.Sprintf("recovery_%d", code))
		}
		final, why := t.inspect(d)
		if why != "" {
			return fail(why)
		}
		if final.fn != s.fn || final.reg != s.reg || !final.matches(j.Base, j.Shift, j.Index+1) {
			return fail("recovery_changed")
		}
	}
	if !after.validResult(result, j.Index, j.Action == "recover") || receipt && !evidence.matches(result) {
		return fail("invalid_evidence")
	}
	clean, f := fiscalTask(object{"status": "ready", "result": result})
	if f != nil {
		return fail("invalid_result")
	}
	a.Data = clean
	return a
}

func (s nativeSnapshot) validResult(result object, index int, recovered bool) bool {
	p, _ := result["fiscalParams"].(object)
	flags, _ := result["warnings"].(object)
	if flags["nonFiscal"] == true || recovered && flags["recovered"] != true {
		return false
	}
	date, _ := p["fiscalDocumentDateTime"].(string)
	stamp, err := time.Parse(time.RFC3339, date)
	sign, _ := p["fiscalDocumentSign"].(string)
	if err != nil || stamp.Format("2006-01-02T15:04:05-07:00") != date || !nativeSign.MatchString(sign) ||
		p["fnNumber"] != s.fn || p["registrationNumber"] != s.reg || p["fiscalDocumentNumber"] != float64(s.last) || p["shiftNumber"] != float64(s.shift) {
		return false
	}
	return index == 0 || index == 3 || p["total"] == float64(1) && p["fiscalReceiptNumber"] == float64(index)
}
