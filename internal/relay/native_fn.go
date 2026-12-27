package relay

import (
	"fmt"
	"regexp"
	"strconv"
	"strings"
)

var nativeHexSign = regexp.MustCompile("^[0-9A-Fa-f]{12}$")

type emulatorRecords interface {
	receiptRecords(int) (object, int)
	lastSummary(int, int) (nativeReceipt, int)
	lastJournal() (object, int)
}

// Separate sources on the approved offline emulator. Its last journal
// has a zero FD. Never take the FD or fiscal sign from that record.
func (s nativeSnapshot) compareEmulator(d emulatorRecords, j nativeJob) (nativeReceipt, string) {
	summary, c := d.lastSummary(s.last, j.Index)
	if c != 0 {
		return nativeReceipt{}, fmt.Sprintf("fn_summary_%d", c)
	}
	if why := s.checkFNRecord(d, j, summary); why != "" {
		return nativeReceipt{}, why
	}
	if why := s.checkLastJournal(d, j, summary); why != "" {
		return nativeReceipt{}, why
	}
	return summary, ""
}

func (s nativeSnapshot) checkFNRecord(d emulatorRecords, j nativeJob, summary nativeReceipt) string {
	fn, c := d.receiptRecords(s.last)
	if c != 0 {
		return fmt.Sprintf("fn_tags_%d", c)
	}
	return s.compareFNTags(fn, j, summary)
}

func (s nativeSnapshot) compareFNTags(fn object, j nativeJob, summary nativeReceipt) string {
	if fn["kind"] != uint(4) && fn["kind"] != uint(3) {
		return "fn_type"
	}
	if fn["1084"] != nil && s.compareItems(fn, j) != "" {
		return "fn_inconsistent"
	}
	if fn["1040"] != float64(s.last) || fn["1037"] != s.reg || fn["1041"] != s.fn || fn["1038"] != float64(s.shift) || fn["1012"] != summary.date {
		return "fn_identity"
	}
	raw, _ := fn["1077"].(string)
	if !nativeHexSign.MatchString(raw) {
		return "fn_sign"
	}
	sign, err := strconv.ParseUint(raw[4:], 16, 32)
	if err != nil || sign == 0 || strconv.FormatUint(sign, 10) != summary.sign {
		return "fn_sign"
	}
	return ""
}

func (s nativeSnapshot) checkLastJournal(d emulatorRecords, j nativeJob, summary nativeReceipt) string {
	tags, c := d.lastJournal()
	if c != 0 {
		return fmt.Sprintf("last_journal_%d", c)
	}
	return s.compareJournalRecord(tags, j, summary)
}

func (s nativeSnapshot) compareJournalRecord(tags object, j nativeJob, summary nativeReceipt) string {
	if tags["1040"] != float64(0) || tags["1012"] != summary.date || tags["fiscalDocumentType"] != "receipt" {
		return "journal_identity"
	}
	return s.compareItems(tags, j)
}

// The SDK returns the parsed FN TLV locally. Only the match and the
// filtered driver result leave the USB process. Never send or store the TLV.
type nativeReceipt struct{ sign, date string }

// ATOL uses the document kind for the archive and the payment direction
// for LAST_RECEIPT. Keep these different domains separate.
type numberedReceipt struct {
	fd, kind int
	summary  nativeReceipt
}
type lastReceipt struct {
	fd, kind int
	oneRuble bool
	summary  nativeReceipt
}

func (l lastReceipt) matches(r numberedReceipt, index int) bool {
	return l.fd == r.fd && l.kind == index && l.oneRuble && l.summary == r.summary
}

func (s nativeSnapshot) compareItems(tags object, j nativeJob) string {
	if tags["1041"] != s.fn || tags["1037"] != s.reg || tags["1038"] != float64(s.shift) ||
		tags["1054"] != float64(j.Index) || tags["1042"] != float64(j.Index) {
		return "wrong_receipt"
	}
	if !matchesTrainingID(tags, j.ID) {
		return "fn_uuid_mismatch"
	}
	if tags["1020"] != float64(1) || tags["1031"] != float64(1) {
		return "wrong_amount"
	}
	for _, key := range []string{"1081", "1215", "1216", "1217"} {
		if v, present := tags[key]; present && v != float64(0) {
			return "wrong_payment"
		}
	}
	items, _ := tags["1059"].([]any)
	if len(items) != 1 {
		return "wrong_lines"
	}
	line, _ := items[0].(object)
	if line["1030"] != "ТЕСТ Росли" || line["1023"] != float64(1) || line["1079"] != float64(1) || line["1043"] != float64(1) {
		return "wrong_position"
	}

	return ""
}

func (r nativeReceipt) matches(result object) bool {
	p, _ := result["fiscalParams"].(object)
	sign, _ := p["fiscalDocumentSign"].(string)
	date, _ := p["fiscalDocumentDateTime"].(string)
	return r.sign == strings.TrimLeft(sign, "0") && date == r.date
}

func matchesTrainingID(tags object, id string) bool {
	// json_getFnDocument.js represents repeatable tags by arrays.
	attr := tags["1084"]
	if many, ok := attr.([]any); ok && len(many) == 1 {
		attr = many[0]
	}
	pair, _ := attr.(object)
	return pair["1085"] == "Росли" && pair["1086"] == id
}

// 199 is an unavailable journal, NEVER evidence that a document is absent.
// The independent FN match remains mandatory even on a journal hit.
func journalConsistent(fd, code, expected int) bool {
	return code == 0 && fd == expected || code == 199 && fd == 0
}
