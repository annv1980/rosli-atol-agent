package agent

import (
	"context"
	"os"
	"path/filepath"
)

// CheckDocumentClosed refers to counters in this exact driver instance.
// Only the child that ran the original request can retain this capability.
type printingDevice interface {
	localDevice
	documentPrint() (printed, closed bool)
}

type originalPrint struct {
	intent       intent
	proof        proof
	marker       string
	path         string
	driver       printingDevice
	reply        Reply
	attempted    bool
	continued    bool
	stage        string
	observedIdle bool
}

func (j Journal) watchOriginal(ctx context.Context, job work, d printingDevice, r Reply) *originalPrint {
	c := job.Command
	if ctx.Err() != nil || j.Dir == "" || c.Action != "submit" || job.Check == nil || c.Guard == nil || c.Guard.FD == nil ||
		c.Guard.Shift == nil || c.Request == nil || len(c.Request.Tasks) != 1 || *job.Check != newIntent(job.Check.Binding, c) {
		return nil
	}
	i := *job.Check
	p, ok := interruptedProof(r, job.Serial, i, false)
	if !ok {
		return nil
	}
	path := filepath.Join(j.Dir, i.ID)
	if saved, ok := readIntent(path, i.Binding, i.ID); !ok || saved != i {
		return nil
	}
	p.Kind, _ = c.Request.Tasks[0]["type"].(string)
	watch := &originalPrint{intent: i, proof: p, path: path, driver: d, reply: r}
	if i.Receipt != "" {
		// The receipt path already captured the counters and the outage.
		raw, err := readRecord(path + ".paper")
		if err != nil || !key.Match(raw) || !p.matches(i) {
			return nil
		}
		watch.marker = string(raw)
		watch.stage = "paper_out"
		return watch
	}
	if p.Kind != "openShift" && p.Kind != "closeShift" {
		return nil
	}
	shift := *c.Guard.Shift
	if p.Kind == "openShift" {
		shift++
	}
	if shift <= 0 || p.Position != (position{job.Serial, c.Guard.FN, c.Guard.Registration, shift, *c.Guard.FD + 1}) ||
		!d.interrupted() {
		return nil
	}
	state, ok := d.printer()
	if !ok || state.Paper || !watch.active(state) || !watch.sameDocument() || ctx.Err() != nil {
		return nil
	}
	watch.marker = state.marker(i, p)
	if persist(path+".paper", []byte(watch.marker)) != nil {
		return nil
	}
	return watch
}

func (w *originalPrint) active(s printerState) bool {
	switch w.proof.Kind {
	case "openShift":
		return s.Receipt == 0 && s.Document == 5
	case "closeShift":
		return s.Receipt == 0 && s.Document == 6
	default:
		return s.active(w.proof)
	}
}

func (w *originalPrint) sameDocument() bool {
	p := w.proof
	if w.intent.Receipt != "" {
		actual, ok := verifyOriginal(w.driver, p.Position.Serial, w.intent)
		return ok && actual == p
	}
	return matchesReport(w.driver, p)
}

// One observation at an ordinary scheduler tick. If a counter or document
// changes, return no proof. A successful ContinuePrint is never a proof.
func (w *originalPrint) observe(ctx context.Context) (Reply, bool) {
	w.stage = ""
	id := w.intent.ID
	wait := Reply{ID: id}
	if ctx.Err() != nil {
		return unknown(id), false
	}
	raw, err := readRecord(w.path + ".paper")
	if err != nil || string(raw) != w.marker {
		return unknown(id), false
	}
	if _, err := os.Lstat(w.path + ".paper.end"); !os.IsNotExist(err) {
		return unknown(id), false
	}
	i, ok := readIntent(w.path, w.intent.Binding, id)
	if !ok || i != w.intent || fingerprint(readAnswer(w.path+".answer", i.Binding, id, i.Digest)) != fingerprint(w.reply) {
		return unknown(id), false
	}
	if w.observedIdle {
		// Once the register was idle, only a positive print reading is
		// relevant. Never reserve or resume a document seen again later.
		printed, closed := w.driver.documentPrint()
		if !closed || !printed {
			return w.retire()
		}
		state, ok := w.driver.printer()
		return w.finish(ctx, ok, state)
	}
	if !w.sameDocument() {
		if now, ok := w.driver.position(); ok && now != w.proof.Position {
			return w.retire()
		}
		return wait, true
	}
	printed, closed := w.driver.documentPrint()
	if !closed {
		return wait, true
	}
	state, ok := w.driver.printer()
	if !ok {
		w.observeProgress(state, false)
		return wait, true
	}
	if state.Document == 0 && state.Receipt == 0 {
		return w.finish(ctx, printed, state)
	}
	if !w.active(state) || state.marker(i, w.proof) != w.marker {
		return w.retire()
	}
	if w.attempted || printed || !state.Paper || !state.Ready {
		w.observeProgress(state, true)
		return wait, true
	}
	if ctx.Err() != nil || persist(w.path+".continue", raw) != nil {
		return unknown(id), false
	}
	w.attempted = true
	if !w.sameDocument() {
		return w.retire()
	}
	printed, closed = w.driver.documentPrint()
	end, ok := w.driver.printer()
	if !closed || !ok || ctx.Err() != nil {
		return w.retire()
	}
	if printed || end != state {
		return w.finish(ctx, printed, end)
	}
	w.continued = w.driver.continuePrint()
	// Printing may still be in progress. Observe again in this driver
	// at the next ordinary poll, without a second attempt.
	printed, closed = w.driver.documentPrint()
	end, ok = w.driver.printer()
	if !ok || !closed || w.active(end) && end.marker(i, w.proof) == w.marker {
		if closed {
			w.observeProgress(end, ok)
		}
		return wait, true
	}
	return w.finish(ctx, printed, end)
}

func (w *originalPrint) finish(ctx context.Context, printed bool, state printerState) (Reply, bool) {
	if printed && state.Receipt == 0 && state.Document == 0 && state.Paper && state.Ready && w.sameDocument() && ctx.Err() == nil {
		if final, ok := w.driver.documentPrint(); ok && final {
			notice := w.reply.printNotice()
			if persist(w.path+".paper.end", []byte(fingerprint(notice))) == nil {
				return notice, false
			}
		}
	}
	return w.retire()
}

func (w *originalPrint) retire() (Reply, bool) {
	_ = persist(w.path+".paper.end", nil)
	return Reply{ID: w.intent.ID}, false
}
