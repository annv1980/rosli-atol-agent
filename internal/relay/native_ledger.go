package relay

import (
	"bytes"
	"encoding/json"
	"io"
	"os"
	"reflect"
	"slices"
	"time"
)

// This per-ticket journal survives the supervisor and DLL host. Its first
// durable intent permanently consumes one of the four dispatch slots.
type nativeEntry struct {
	WorkerExit                                                          int `json:",omitempty"`
	Trial, Step                                                         string
	At                                                                  int64
	PID, Worker, Index, FD, Shift, Count, Receipt, Journal, JournalCode int
	FNMatch                                                             bool
	ID                                                                  string `json:",omitempty"`
	Error                                                               string `json:",omitempty"`
	Proof                                                               object `json:",omitempty"`
}

type nativeLedger struct {
	file               *os.File
	trial              string
	base, shift, index int
	ids                [4]string
	pending            string
	lastStep           string
	proofs             [4]object
	stopped            bool
	retries            int
}

const ledgerLimit = 65536

// Read the same bounded snapshot for replay and for the empty-shift tool.
// Only records produced by append are valid, including explicit zero counters.
func readNativeLedger(file *os.File, trial string) (*nativeLedger, []nativeEntry) {
	if !uuidPattern.MatchString(trial) {
		return nil, nil
	}
	b, err := io.ReadAll(io.NewSectionReader(file, 0, ledgerLimit+1))
	if err != nil || len(b) > ledgerLimit {
		return nil, nil
	}
	l := &nativeLedger{file: file, trial: trial}
	var entries []nativeEntry
	for line := range bytes.Lines(b) {
		var e nativeEntry
		if json.Unmarshal(line, &e) != nil || !l.apply(e) {
			return nil, nil
		}
		raw, err := json.Marshal(e)
		if err != nil || !bytes.Equal(line, append(raw, '\n')) {
			return nil, nil
		}
		entries = append(entries, e)
	}
	return l, entries
}

func (l *nativeLedger) recovering() bool {
	return l.lastStep == "recover" || l.lastStep == "reconnect"
}

func (l *nativeLedger) apply(e nativeEntry) bool {
	if l.stopped || e.Trial != l.trial || e.Index != l.index || e.Step != "proof" && e.Proof != nil {
		return false
	}
	if e.Error != "" && e.Step != "stop" && e.Step != "link_lost" && e.Step != "reconnect" {
		return false
	}
	if e.Step != "intent" && e.ID != l.pending {
		return false
	}
	switch e.Step {
	case "verified":
		if l.base != 0 || e.FD < 1 || e.Shift < 0 || e.Receipt != 0 {
			return false
		}
		l.base, l.shift = e.FD, e.Shift+1
	case "resume":
		if l.base == 0 {
			return false
		}
	case "intent":
		if l.base == 0 || l.index >= len(l.ids) || l.pending != "" || !uuidPattern.MatchString(e.ID) || slices.Contains(l.ids[:], e.ID) {
			return false
		}
		l.ids[l.index], l.pending = e.ID, e.ID
	case "calling", "returned", "detached", "recover":
		if l.pending == "" || e.Step == "calling" && l.lastStep != "intent" || e.Step == "returned" && l.lastStep != "calling" {
			return false
		}
	case "link_lost", "reconnect":
		if l.index != 1 || l.pending == "" || !l.recordOutage(e) {
			return false
		}
	case "proof":
		if l.pending == "" || !l.validProof(e) {
			return false
		}
		l.proofs[l.index] = e.Proof
		l.pending = ""
		l.index++
	case "complete":
		if l.index != 4 || e.FD != l.base+4 || e.Shift != l.shift || e.Receipt != 0 || e.Count != trialReceiptCounts[l.index-1] {
			return false
		}
		l.stopped = true
	case "stop":
		if e.Error == "" {
			return false
		}
		l.stopped = true
	default:
		return false
	}
	l.lastStep = e.Step
	return true
}

func (l *nativeLedger) validProof(e nativeEntry) bool {
	if e.FD != l.base+l.index+1 || e.Shift != l.shift || e.Receipt != 0 || e.Count != trialReceiptCounts[l.index] {
		return false
	}
	receipt := isTrainingReceipt(l.index)
	if l.lastStep != "returned" && !(receipt && l.recovering()) {
		return false
	}
	if receipt && (!journalConsistent(e.Journal, e.JournalCode, e.FD) || !e.FNMatch) {
		return false
	}
	safe, f := fiscalTask(e.Proof)
	if f != nil || e.Proof["status"] != "ready" || e.Proof["error"] != nil || !reflect.DeepEqual(safe, e.Proof) {
		return false
	}
	result, _ := e.Proof["result"].(object)
	p, _ := result["fiscalParams"].(object)
	fn, _ := p["fnNumber"].(string)
	reg, _ := p["registrationNumber"].(string)
	if e.Index > 0 {
		first, _ := l.proofs[0]["result"].(object)
		identity, _ := first["fiscalParams"].(object)
		if fn != identity["fnNumber"] || reg != identity["registrationNumber"] {
			return false
		}
	}
	s := nativeSnapshot{last: e.FD, shift: e.Shift, fn: fn, reg: reg}
	return fnPattern.MatchString(fn) && nativeReg.MatchString(reg) && s.validResult(result, l.index, l.recovering())
}

func (l *nativeLedger) append(step, id string, a nativeAnswer) bool {
	e := nativeEntry{Trial: l.trial, Step: step, At: time.Now().UnixMilli(), PID: os.Getpid(), Worker: a.PID, WorkerExit: a.WorkerExit, Index: l.index, ID: id,
		FD: a.FD, Shift: a.Shift, Count: a.Count, Receipt: a.Receipt, Journal: a.Journal, JournalCode: a.JournalCode, FNMatch: a.FNMatch, Error: a.Error}
	if step == "proof" {
		e.Proof = a.Data
	}
	next := *l
	if !next.apply(e) {
		return false
	}
	b, err := json.Marshal(e)
	info, statErr := l.file.Stat()
	if err != nil || statErr != nil || info.Size()+int64(len(b))+1 > ledgerLimit {
		return false
	}
	if _, err = l.file.Write(append(b, '\n')); err != nil || l.file.Sync() != nil {
		return false
	}
	*l = next
	return true
}
