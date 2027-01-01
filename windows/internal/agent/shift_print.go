package agent

import (
	"strconv"
	"time"
)

// A report has no selectable UUID in ContinuePrint. Check its full FN
// record and the unchanged head before trusting the original driver.
func matchesReport(d printingDevice, p proof) bool {
	before, ok := d.position()
	if !ok || before != p.Position || before.FD < 1 {
		return false
	}
	raw, code := d.call(object{"type": "getFnDocument", "fiscalDocumentNumber": before.FD, "withRawData": false}, nil)
	tags, _ := raw["documentTLV"].(object)
	if code != 0 || tags["short"] != false || tags["fiscalDocumentType"] != p.Kind || tags["1040"] != float64(before.FD) ||
		tags["1041"] != before.FN || tags["1037"] != before.Registration || tags["1038"] != float64(before.Shift) || tags["1012"] != p.Date {
		return false
	}
	const layout = "2006-01-02T15:04:05-07:00"
	date, err := time.Parse(layout, p.Date)
	if err != nil || date.Format(layout) != p.Date {
		return false
	}
	value, _ := tags["1077"].(string)
	encoded, err := strconv.ParseUint(value, 16, 48)
	if err != nil || len(value) != 12 {
		return false
	}
	sign, err := strconv.ParseUint(p.Sign, 10, 32)
	after, ok := d.position()
	return ok && before == after && err == nil && sign != 0 && uint32(encoded) == uint32(sign)
}

// A fresh driver cannot recover the saved counters of CheckDocumentClosed.
// Only retire a previously verified report after it is gone or superseded.
// Never issue a report, continue printing or confirm success on this path.
func observePriorReport(d paperDevice, path, serial string, i intent, marker string) paperObservation {
	r := readAnswer(path+".answer", i.Binding, i.ID, i.Digest)
	p, ok := interruptedProof(r, serial, i, false)
	if !ok {
		return paperObservation{}
	}
	for _, kind := range []string{"openShift", "closeShift"} {
		p.Kind = kind
		if (printerState{}).marker(i, p) != marker {
			continue
		}
		now, ok := d.position()
		if !ok {
			return paperObservation{Waiting: true}
		}
		if now.Serial != serial || now.FN != p.Position.FN || now.Registration != p.Position.Registration {
			return paperObservation{}
		}
		if now.FD > p.Position.FD {
			return paperObservation{Replaced: true}
		}
		if now != p.Position {
			return paperObservation{}
		}
		state, ok := d.printer()
		if ok && state.Document == 0 && state.Receipt == 0 {
			return paperObservation{Inactive: true}
		}
		return paperObservation{Waiting: true}
	}
	return paperObservation{}
}
