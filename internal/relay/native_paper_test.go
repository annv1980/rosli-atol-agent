package relay

import (
	"bytes"
	"encoding/json"
	"strings"
	"testing"
)

func sampleRoll(t *testing.T) (refundFacts, refundFacts) {
	t.Helper()
	d, ref := refundExample()
	d.current.active = 2
	before := reconcileRefund(interruptedRefund{d}, ref)
	d.current.active = 0
	d.current.paper = true
	after := reconcileRefund(d, ref)
	if len(d.docs) != 3 || d.reads != 0 {
		t.Fatal("unexpected command")
	}
	return before, after
}

func rollInput(t *testing.T, reports ...refundFacts) string {
	t.Helper()
	var buf bytes.Buffer
	for _, f := range reports {
		if err := json.NewEncoder(&buf).Encode(f); err != nil {
			t.Fatal(err)
		}
	}
	return buf.String()
}

func TestPaperChangeKeepsThreeIndependentObservations(t *testing.T) {
	for _, test := range []string{"all_match", "no_journal", "no_paper", "still_open", "wrong_uuid", "foreign_sale", "wrong_total", "guid_conflict", "prior_inconclusive", "open_cover", "blocked"} {
		t.Run(test, func(t *testing.T) {
			before, after := sampleRoll(t)
			switch test {
			case "no_journal":
				after.ReadJournalCode = 93
				after.UUIDMatch = false
				after.JournalCheck = "last_journal_93"
			case "no_paper":
				after.Paper = false
			case "open_cover":
				after.CoverOpen = true
			case "blocked":
				after.Blocked = true
			case "still_open":
				after.Active = 2
			case "wrong_uuid":
				after.UUIDMatch = false
				after.JournalCheck = "fn_uuid_mismatch"
			case "foreign_sale":
				after.SaleUUID = true
				after.UUIDMatch = false
			case "wrong_total":
				after.JournalCheck = "wrong_amount"
			case "guid_conflict":
				after.JournalCode = 0
				after.LookupFD = after.FD - 1
			case "prior_inconclusive":
				after.PriorFD = false
			}
			p, err := CompareTrainingRoll(strings.NewReader(rollInput(t, before, after)))
			if err != nil || !p.CountersUnchanged || p.BeforeJournal.UUIDMatch != nil || p.BeforeJournal.ReadCode != 93 ||
				p.PaperDetected != after.Paper || p.CoverOpen != after.CoverOpen || p.Blocked != after.Blocked || p.ActiveCleared != (after.Active == 0) ||
				p.PriorFDVerified != after.PriorFD || p.AfterJournal.ReadCode != after.ReadJournalCode || p.AfterJournal.GUIDCode != after.JournalCode {
				t.Fatal(p, err)
			}
			got := p.AfterJournal.UUIDMatch
			if (got == nil) != (test == "no_journal") || got != nil && *got != after.UUIDMatch {
				t.Fatal("a missing record is not a mismatched UUID")
			}
			match := after.UUIDMatch && test != "guid_conflict" && test != "wrong_total"
			if p.AfterJournal.DetailsMatch != match {
				t.Fatal(p)
			}
			output, _ := json.Marshal(p)
			for _, key := range []string{"Printed", "print_confirmed", "refund_registered", sampleFN, nativeRegTest, trialCommand(2).ID} {
				if bytes.Contains(output, []byte(key)) {
					t.Fatal("unobserved or private field")
				}
			}
		})
	}
}

func TestPaperComparisonRejectsUnrelatedResults(t *testing.T) {
	before, after := sampleRoll(t)
	for _, change := range []func(*refundFacts){
		func(f *refundFacts) { f.Shift++ },
		func(f *refundFacts) { f.FD++ },
		func(f *refundFacts) { f.Count++ },
		func(f *refundFacts) { f.Stable = false },
		func(f *refundFacts) { f.OneRuble = false },
		func(f *refundFacts) { f.SameSign = false },
		func(f *refundFacts) { f.LastKind = 1 },
		func(f *refundFacts) { f.LastFN = false },
		func(f *refundFacts) { f.ArchiveNumber++ },
	} {
		f := after
		change(&f)
		if _, err := comparePaper(before, f); err == nil {
			t.Fatal("different result accepted")
		}
	}
	if _, err := comparePaper(after, before); err == nil {
		t.Fatal("reversed order")
	}
}

func TestPaperComparisonRejectsDamagedOrUnfilteredInput(t *testing.T) {
	before, after := sampleRoll(t)
	valid := rollInput(t, before, after)
	for _, s := range []string{"", rollInput(t, before), valid + "{}", valid + "?", valid + strings.Repeat(" ", 8192),
		strings.Replace(valid, `"Active":0,`, "", 1), strings.Replace(valid, `"Paper":false`, `"Paper":null`, 1),
		strings.Replace(valid, `"Paper":false`, `"Paper":true,"Paper":false`, 1),
		strings.Replace(valid, `"Paper":true`, `"extra":"private","Paper":true`, 1),
	} {
		if _, err := CompareTrainingRoll(strings.NewReader(s)); err == nil || strings.Contains(err.Error(), "private") {
			t.Fatal("unexpected input handling")
		}
	}
}
