package agent

import (
	"context"
	"os"
	"path/filepath"
	"strconv"
	"time"
)

// Only a result lookup can request this local read. The cloud has no recover action.
// A damaged answer is never overwritten, even after independent proof.
func (j Journal) recoverMissing(ctx context.Context, a Access, c Command, invoke DeviceCall, stop Reply) Reply {
	path := filepath.Join(j.Dir, c.ID)
	binding := a.Public + "/" + a.Serial + "/" + a.Device
	i, ok := readIntent(path, binding, c.ID)
	if !ok || !key.MatchString(i.Receipt) || c.Action != "result" || c.Request != nil || ctx.Err() != nil {
		return stop
	}
	if _, err := os.Lstat(path + ".recovered"); !os.IsNotExist(err) {
		r := readAnswer(path+".recovered", binding, c.ID, i.Digest)
		if verifiedRecovery(r, a.Serial, i) {
			return r
		}
		return stop
	}
	r := invoke(ctx, a.Serial, Command{Action: "recover", Device: c.Device, ID: i.ID, check: &i})
	if !stop.invalidSum(c.ID) && r.ID == c.ID && r.Stop == "unresolved_document" && r.JournalError == journalError && r.Error == "" && r.Data == nil {
		return r
	}
	if r.Data != nil && stop.journalFailure(c.ID) {
		r.JournalError = journalError
	}
	if !verifiedRecovery(r, a.Serial, i) || !i.saveAnswer(path+".recovered", r) {
		return stop
	}
	return r
}

// Only the existing USB child executes this operation. No document payload is accepted.
func inspectReceipt(d receiptReader, serial string, cmd Command, i intent) Reply {
	if cmd.Action != "recover" || cmd.Request != nil || cmd.ID != i.ID || !key.MatchString(i.Receipt) {
		return unknown(cmd.ID)
	}
	p, ok, code := readOriginal(d, serial, i, true)
	r := i.unresolved()
	if ok {
		r = p.reply(i.ID)
	}
	if code == journalError {
		r.JournalError = code
	}
	return r
}

// Archive and journal reads expose only the comparison fields to this code.
// No write method is present on the recovery interface.
type receiptReader interface {
	position() (position, bool)
	byGUID(id string) (int, []byte, int)
	byNumber(fd int) ([]byte, string, int)
	byGUIDBytes(key []byte) (int, []byte, int)
	archive(fd int) (object, bool)
	journal() (object, int)
}
type position struct {
	Serial, FN, Registration string
	Shift, FD                int
}
type proof struct {
	Position   position
	Kind       string
	Number     int
	Sign, Date string
	Total      float64
}

func (p proof) matches(i intent) bool {
	sign, err := strconv.ParseUint(p.Sign, 10, 32)
	if err != nil || sign == 0 || p.Position.Shift <= 0 || p.Position.FD <= 0 || p.Number <= 0 || p.Total <= 0 {
		return false
	}
	const layout = "2006-01-02T15:04:05-07:00"
	if date, err := time.Parse(layout, p.Date); err != nil || date.Format(layout) != p.Date {
		return false
	}
	fd := p.Position.FD - 1
	g := Guard{FN: p.Position.FN, Registration: p.Position.Registration, Shift: &p.Position.Shift, FD: &fd}
	return fingerprint([]any{i.ID, g, p.Kind, p.Total}) == i.Receipt
}

const (
	journalError    = 199
	invalidSumError = 16
)

// Only the exact ProcessJson error envelope qualifies. Missing result,
// explicit null and additional provider fields are different observations.
func (r Reply) driverFailed(id string, code int) bool {
	return r.ID == id && r.Data != nil && fingerprint(r) == fingerprint(driverFailure(id, code))
}

// The installer uses these value methods to recognize the original
// .answer independently from validation of any later .recovered proof.
func (r Reply) journalFailure(id string) bool { return r.driverFailed(id, journalError) }
func (r Reply) invalidSum(id string) bool     { return r.driverFailed(id, invalidSumError) }

func (r Reply) needsLookup(id string) bool {
	return r.Stop != "" || r.journalFailure(id) || r.invalidSum(id)
}

// A printer operation has no FD selector. Never let a historical receipt
// authorize it, even when the archive and all three lookups agree.
func verifyOriginal(d receiptReader, serial string, i intent) (proof, bool) {
	p, ok, _ := readOriginal(d, serial, i, false)
	return p, ok
}

func readOriginal(d receiptReader, serial string, i intent, lookupOnly bool) (proof, bool, int) {
	var zero proof
	before, ok := d.position()
	if !ok || before.Serial != serial || before.FD <= 0 || before.Shift <= 0 || !uuid.MatchString(i.ID) {
		return zero, false, 0
	}
	entry, ok := locateReceipt(d, i.ID)
	if !ok || entry.FD > before.FD || entry.FD != before.FD && !lookupOnly {
		return zero, false, entry.Code
	}
	fn, ok := d.archive(entry.FD)
	if !ok {
		return zero, false, 0
	}
	original := before
	original.FD = entry.FD
	p, ok := parseOriginal(original, i, fn)
	if !ok {
		return zero, false, 0
	}
	match, code := entry.matchesArchive(d, before.FD, p, fn, lookupOnly)
	if !match {
		return zero, false, code
	}
	after, ok := d.position()
	return p, ok && before == after, code
}

func parseOriginal(before position, i intent, fn object) (proof, bool) {
	var zero proof
	if fn["1040"] != float64(before.FD) || fn["1041"] != before.FN || fn["1037"] != before.Registration || fn["1038"] != float64(before.Shift) {
		return zero, false
	}
	if mark, present := fn["1084"]; present {
		attr, _ := mark.(object)
		if attr["1085"] != "Росли" || attr["1086"] != i.ID {
			return zero, false
		}
	}
	p := proof{Position: before}
	switch fn["1054"] {
	case float64(1):
		p.Kind = "sell"
	case float64(2):
		p.Kind = "sellReturn"
	default:
		return zero, false
	}
	number, _ := fn["1042"].(float64)
	p.Number = int(number)
	p.Total, _ = fn["1020"].(float64)
	p.Date, _ = fn["1012"].(string)
	raw, _ := fn["1077"].(string)
	if len(raw) != 12 || float64(p.Number) != number {
		return zero, false
	}
	if _, err := strconv.ParseUint(raw, 16, 48); err != nil {
		return zero, false
	}
	sign, _ := strconv.ParseUint(raw[4:], 16, 32)
	p.Sign = strconv.FormatUint(sign, 10)
	if !p.matches(i) {
		return zero, false
	}
	return p, true
}

func (p proof) reply(id string) Reply {
	params := object{"fnNumber": p.Position.FN, "registrationNumber": p.Position.Registration,
		"fiscalDocumentNumber": p.Position.FD, "shiftNumber": p.Position.Shift, "fiscalReceiptNumber": p.Number,
		"total": p.Total, "fiscalDocumentSign": p.Sign, "fiscalDocumentDateTime": p.Date}
	// The FN has no evidence of paper delivery.
	result := object{"fiscalParams": params, "warnings": object{"notPrinted": true, "recovered": true}}
	return Reply{ID: id, Data: object{"uuid": id, "results": []object{{"status": "ready", "result": result}}}}
}
