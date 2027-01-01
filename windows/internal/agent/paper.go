package agent

import (
	"context"
	"os"
	"path/filepath"
)

// There is no receipt selector on ContinuePrint. This interface cannot
// register a document, print a copy, cancel a receipt or close a shift.
type paperDevice interface {
	receiptReader
	interrupted() bool
	printer() (printerState, bool)
	continuePrint() bool
}

type printerState struct {
	Receipt, Document               uint
	ReceiptCounter, DocumentCounter uint
	Total                           float64
	Paper, Ready                    bool
}

type paperObservation struct{ Waiting, Attempted, Inactive, Replaced bool }

func (s printerState) active(p proof) bool {
	kind := uint(1)
	if p.Kind == "sellReturn" {
		kind = 2
	}
	return s.Receipt == kind && s.Document == kind && s.Total == p.Total
}

// DT_RECEIPT_STATE counters are internal to the register. Compare them
// across observations, never to the FN document/receipt numbers.
func (s printerState) marker(i intent, p proof) string {
	return fingerprint([]any{i.Checksum, p, s.ReceiptCounter, s.DocumentCounter})
}

// Called only in the original document's driver session. A notPrinted
// warning or a recovered answer alone cannot start unattended printing.
func (j Journal) recordInterruption(ctx context.Context, serial string, i intent, r Reply, d paperDevice) {
	p, ok := receiptProof(r, serial, i, false)
	if !ok || ctx.Err() != nil || !d.interrupted() {
		return
	}
	state, ok := d.printer()
	if !ok || state.Paper || !state.active(p) {
		return
	}
	actual, ok := verifyOriginal(d, serial, i)
	if !ok || actual != p || ctx.Err() != nil {
		return
	}
	path := filepath.Join(j.Dir, i.ID)
	if saved, ok := readIntent(path, i.Binding, i.ID); !ok || saved != i {
		return
	}
	// Failure to store the observation cannot authorize a future attempt.
	if persist(path+".paper", []byte(state.marker(i, p))) != nil {
		return
	}
}

// Only the local scheduler sees this reply. Retiring a watch does not
// change the original warning or acknowledge paper delivery.
func (j Journal) paperJob(ctx context.Context, serial string, i intent, d paperDevice) Reply {
	observed := j.observePaper(ctx, serial, i, d)
	if observed.Waiting {
		return Reply{ID: i.ID}
	}
	if observed.Inactive || observed.Replaced || observed.Attempted {
		if persist(filepath.Join(j.Dir, i.ID+".paper.end"), nil) == nil {
			return Reply{ID: i.ID}
		}
	}
	return unknown(i.ID)
}

// One idle turn, with the original child and exclusive USB ownership.
// Inactive describes the device only. It never rewrites the fiscal answer.
func (j Journal) observePaper(ctx context.Context, serial string, i intent, d paperDevice) paperObservation {
	var observation paperObservation
	if ctx.Err() != nil || !uuid.MatchString(i.ID) || i.Receipt != "" && !key.MatchString(i.Receipt) {
		return observation
	}
	path := filepath.Join(j.Dir, i.ID)
	if saved, ok := readIntent(path, i.Binding, i.ID); !ok || saved != i {
		return observation
	}
	if _, err := os.Lstat(path + ".paper.end"); !os.IsNotExist(err) {
		return observation
	}
	raw, err := readRecord(path + ".paper")
	if err != nil || !key.Match(raw) {
		return observation
	}
	if i.Receipt == "" {
		return observePriorReport(d, path, serial, i, string(raw))
	}
	p, ok, code := readOriginal(d, serial, i, false)
	if !ok {
		if code == 2 || code == 241 {
			_, err := os.Lstat(path + ".continue")
			observation.Waiting = os.IsNotExist(err)
		}
		return observation
	}
	state, ok := d.printer()
	if !ok {
		observation.Waiting = true
		return observation
	}
	observation.Inactive = state.Document == 0 && state.Receipt == 0
	if !state.active(p) || string(raw) != state.marker(i, p) {
		observation.Replaced = !observation.Inactive
		return observation
	}
	if !state.Paper || !state.Ready {
		observation.Waiting = true
		return observation
	}
	if ctx.Err() != nil {
		return observation
	}
	// Reserve durably before crossing the DLL boundary. The last two reads
	// also cover autonomous completion between the initial and final polls.
	if persist(path+".continue", raw) != nil {
		return observation
	}
	latest, ok := verifyOriginal(d, serial, i)
	if !ok || latest != p {
		return observation
	}
	final, ok := d.printer()
	if !ok || final != state || ctx.Err() != nil {
		return observation
	}
	observation.Attempted = true
	d.continuePrint()
	// The return code cannot establish completion, even on a lost response.
	after, ok := verifyOriginal(d, serial, i)
	if !ok || after != p {
		return observation
	}
	end, ok := d.printer()
	observation.Inactive = ok && end.Receipt == 0 && end.Document == 0
	return observation
}
