package relay

import (
	"bytes"
	"encoding/json"
	"errors"
	"io"
)

// Only the two redacted reports from nativereconcile are consumed. These
// facts never authorize an operation or prove that paper left the printer.
type paperComparison struct {
	Shift, FD, Count                                     int
	CountersUnchanged, PaperDetected, CoverOpen, Blocked bool
	ActiveCleared, PriorFDVerified                       bool
	BeforeJournal, AfterJournal                          paperJournal
}

// A failed read is different from a readable entry with a missing or wrong
// UUID. Preserve both driver codes even when the last record can be read.
type paperJournal struct {
	GUIDCode, ReadCode int
	UUIDMatch          *bool
	DetailsMatch       bool
}

func (f refundFacts) paperJournal() paperJournal {
	j := paperJournal{GUIDCode: f.JournalCode, ReadCode: f.ReadJournalCode}
	if f.ReadJournalCode == 0 {
		match := f.UUIDMatch
		j.UUIDMatch = &match
		j.DetailsMatch = match && !f.SaleUUID && f.JournalCheck == "" &&
			journalConsistent(f.LookupFD, f.JournalCode, f.FD)
	}
	return j
}

func (f refundFacts) observedRefund() bool {
	return f.Stable && f.LastFN && f.Shift > 0 && f.FD > 1 && f.Count == 2 &&
		f.LastCode == 0 && f.LastNumber == f.FD && f.LastKind == 2 && f.OneRuble &&
		f.ArchiveCode == 0 && f.ArchiveNumber == f.FD && f.ArchiveKind == 3 &&
		f.SameDate && f.SameSign && f.FNCheck == ""
}

func comparePaper(before, after refundFacts) (paperComparison, error) {
	var p paperComparison
	if !before.observedRefund() || before.Paper || before.CoverOpen || before.Active != 2 {
		return p, errors.New("invalid_no_paper_baseline")
	}
	if !after.Stable {
		return p, errors.New("unstable_second_read")
	}
	p.Shift, p.FD, p.Count = after.Shift, after.FD, after.Count
	p.CountersUnchanged = after.Shift == before.Shift && after.FD == before.FD && after.Count == before.Count
	if !p.CountersUnchanged {
		return p, errors.New("counters_changed")
	}
	if !after.observedRefund() {
		return p, errors.New("refund_not_verified")
	}
	p.PaperDetected, p.CoverOpen, p.Blocked = after.Paper, after.CoverOpen, after.Blocked
	p.ActiveCleared = after.Active == 0
	p.BeforeJournal, p.AfterJournal = before.paperJournal(), after.paperJournal()
	p.PriorFDVerified = after.PriorFD
	return p, nil
}

// Require complete, unmodified native JSON objects. In particular a missing
// Paper or Active field must not be interpreted as a negative sensor reading.
func CompareTrainingRoll(input io.Reader) (paperComparison, error) {
	var zero paperComparison
	const limit = 8192
	raw, err := io.ReadAll(io.LimitReader(input, limit+1))
	if err != nil || len(raw) > limit {
		return zero, errors.New("invalid_report_size")
	}
	dec := json.NewDecoder(bytes.NewReader(raw))
	var reports [2]refundFacts
	for i := range reports {
		var record json.RawMessage
		if dec.Decode(&record) != nil || json.Unmarshal(record, &reports[i]) != nil {
			return zero, errors.New("invalid_report")
		}
		expected, err := json.Marshal(reports[i])
		var compact bytes.Buffer
		if err != nil || json.Compact(&compact, record) != nil || !bytes.Equal(compact.Bytes(), expected) {
			return zero, errors.New("incomplete_or_modified_report")
		}
	}
	if dec.Decode(new(any)) != io.EOF {
		return zero, errors.New("unexpected_input")
	}
	return comparePaper(reports[0], reports[1])
}
