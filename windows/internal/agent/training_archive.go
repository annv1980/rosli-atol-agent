package agent

import (
	"context"
	"strconv"
	"time"
)

// LIBFPTR_ERROR_NO_DOCUMENTS_FOUND_IN_JOURNAL in 10.10.9.0. This is
// supplementary to the full confirmed range. Error 199 proves nothing.
func journalEmpty(d receiptReader, id string) bool {
	fd, guid, code := d.byGUID(id)
	return code == 232 && fd == 0 && len(guid) == 0
}

func (s correctionTrial) current(d trainingDriver, device string, head int) (object, bool) {
	a, reason := readDevice(d, s.Before.Serial, device, true)
	if reason != "" {
		return nil, false
	}
	fn := a["fnInfo"].(object)
	reg := a["registration"].(object)["device"].(object)
	shift := a["shiftStatus"].(object)
	status := a["deviceStatus"].(object)
	return a, fn["fnFfdVersion"] == "1.2" && reg["ffdVersion"] == "1.2" && reg["offlineMode"] == true &&
		a["deviceInfo"].(object)["ffdVersion"] == "1.2" && fn["serial"] == s.Before.FN &&
		reg["registrationNumber"] == s.Before.Registration && shift["number"] == float64(s.Before.Shift) &&
		shift["state"] == "opened" && status["fnFiscal"] == true && status["fnPresent"] == true &&
		a["fnStatus"].(object)["fiscalDocumentNumber"] == float64(head)
}

func (s correctionTrial) document(d driver, fd int) (object, bool) {
	raw, code := d.call(object{"type": "getFnDocument", "fiscalDocumentNumber": fd, "withRawData": false}, nil)
	v, ok := raw["documentTLV"].(object)
	return v, ok && code == 0 && v["short"] == false && v["1040"] == float64(fd) && v["1209"] == float64(4) &&
		v["1041"] == s.Before.FN && v["1037"] == s.Before.Registration
}

func (s correctionTrial) verifyHistory(ctx context.Context, d trainingDriver, device string, head int) (object, bool) {
	first := s.First
	if first < 1 || first > s.Before.FD || !key.MatchString(s.History) || s.Before.Shift < 1 || ctx.Err() != nil {
		return nil, false
	}
	before, ok := s.current(d, device, head)
	if !ok || !journalEmpty(d, s.Original) {
		return nil, false
	}
	var hashes []string
	for offset := range s.Before.FD - first + 1 {
		fd := first + offset
		if ctx.Err() != nil {
			return nil, false
		}
		v, ok := s.document(d, fd)
		if !ok || first == fd && v["fiscalDocumentType"] != "openShift" {
			return nil, false
		}
		hashes = append(hashes, fingerprint(v))
	}
	if fingerprint(hashes) != s.History {
		return nil, false
	}
	after, ok := s.current(d, device, head)
	return after, ok && fingerprint(before) == fingerprint(after) && journalEmpty(d, s.Original)
}

func (s correctionTrial) readCorrection(ctx context.Context, d trainingDriver) (Reply, bool) {
	head := s.Before.FD + 1
	if _, ok := s.verifyHistory(ctx, d, "", head); !ok {
		return Reply{}, false
	}
	entry, ok := locateReceipt(d, s.ID)
	if !ok || entry.FD != head {
		return Reply{}, false
	}
	v, ok := s.document(d, head)
	if !ok || v["fiscalDocumentType"] != "receiptCorrection" || v["1054"] != float64(1) ||
		v["1038"] != float64(s.Before.Shift) || v["1020"] != s.Total || s.Total <= 0 || v["1012"] != entry.Date {
		return Reply{}, false
	}
	if attr, present := v["1084"]; present {
		mark, _ := attr.(object)
		if mark["1085"] != "Росли" || mark["1086"] != s.ID {
			return Reply{}, false
		}
	}
	const layout = "2006-01-02T15:04:05-07:00"
	date, err := time.Parse(layout, entry.Date)
	if err != nil || date.Format(layout) != entry.Date {
		return Reply{}, false
	}
	raw, _ := v["1077"].(string)
	sign, err := strconv.ParseUint(raw, 16, 48)
	if len(raw) != 12 || err != nil || uint32(sign) == 0 {
		return Reply{}, false
	}
	if _, ok := s.current(d, "", head); !ok || !journalEmpty(d, s.Original) || ctx.Err() != nil {
		return Reply{}, false
	}
	params := object{"fnNumber": s.Before.FN, "registrationNumber": s.Before.Registration,
		"fiscalDocumentNumber": head, "shiftNumber": s.Before.Shift, "fiscalDocumentSign": strconv.FormatUint(sign&0xffffffff, 10),
		"fiscalDocumentDateTime": entry.Date, "total": s.Total}
	result := object{"fiscalParams": params, "warnings": object{"notPrinted": true, "recovered": true}}
	return Reply{ID: s.ID, Data: object{"uuid": s.ID, "results": []object{{"status": "ready", "result": result}}}}, true
}
