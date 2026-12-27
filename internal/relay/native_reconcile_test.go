package relay

import (
	"encoding/json"
	"strings"
	"testing"
)

type refundFixture struct {
	*simulatedUSB
	observationCount int
	current          refundObservation
	adjust           func(*refundObservation)
	badPrior         bool
}

func (d *refundFixture) observation() (refundObservation, string) {
	d.observationCount++
	s := d.current
	if d.adjust != nil && d.observationCount > 1 {
		d.adjust(&s)
	}
	return s, ""
}
func (d *refundFixture) findByNumber(int) int { return 199 }
func (d *refundFixture) fnRecord(fd int) (numberedReceipt, int) {
	if fd == 44 && d.badPrior {
		return numberedReceipt{}, 123
	}
	return numberedReceipt{fd, 3, nativeReceipt{"123456", nativeDate}}, 0
}
func (d *refundFixture) fnLast() (lastReceipt, int) {
	return lastReceipt{42 + len(d.docs), len(d.docs) - 1, true, nativeReceipt{"123456", nativeDate}}, 0
}
func (d *refundFixture) receiptRecords(fd int) (object, int) {
	tags, c := d.simulatedUSB.receiptRecords(fd)
	if fd == 44 {
		tags["1040"] = float64(44)
	}
	return tags, c
}

func refundExample() (*refundFixture, refundReference) {
	ref := refundReference{Shift: 4, SaleFD: 44, Sale: trialCommand(1).ID, Refund: trialCommand(2).ID}
	d := &simulatedUSB{code: 199}
	for i := 0; i <= 2; i++ {
		c := trialCommand(i)
		d.docs = append(d.docs, nativeJob{Index: i, Task: &c, ID: c.ID}.document())
	}
	return &refundFixture{simulatedUSB: d, current: refundObservation{serial: "123456789", fn: sampleFN, reg: nativeRegTest, shift: 4, fd: 45, count: 2}}, ref
}

func TestRefundReadWithoutPaper(t *testing.T) {
	for _, test := range []string{"paper_out", "paper_in", "blocked", "journal_hit", "only_sale", "prior", "prior_shift", "wrong_uuid", "wrong_sign", "total", "different_fd", "changed", "changed_fn", "wrong_shift", "active", "foreign_hit", "busy"} {
		t.Run(test, func(t *testing.T) {
			d, r := refundExample()
			switch test {
			case "paper_in":
				d.current.paper = true
			case "blocked":
				d.current.blocked = true
				d.current.coverOpen = true
			case "journal_hit":
				d.code, d.journal = 0, 45
			case "only_sale":
				d.docs = d.docs[:2]
				d.current.fd = 44
				d.current.count = 1
			case "prior":
				d.badPrior = true
			case "prior_shift":
				r.SaleFD++
			case "wrong_uuid":
				r.Refund = trialCommand(3).ID
			case "wrong_sign":
				d.change = func(tags object) { tags["1077"] = "000000000001" }
			case "total":
				d.change = func(tags object) { tags["1020"] = float64(2) }
			case "different_fd":
				d.current.fd++
			case "changed":
				d.adjust = func(s *refundObservation) { s.count++ }
			case "changed_fn":
				d.adjust = func(s *refundObservation) { s.fn = "9999999999999999" }
			case "wrong_shift":
				r.Shift++
			case "active":
				d.current.active = 2
			case "foreign_hit":
				d.code, d.journal = 0, 44
			case "busy":
				d.code = 55
			}
			n := len(d.docs)
			f := reconcileRefund(d, r)
			want := test == "paper_out" || test == "paper_in" || test == "blocked" || test == "journal_hit"
			if (f.Outcome == "refund_registered") != want || len(d.docs) != n || d.reads != 0 {
				t.Fatal(f.Outcome)
			}
			if want && (!f.Stable || !f.PriorFD || !f.UUIDMatch || !f.LastFN || f.Paper != d.current.paper || d.observationCount != 2) {
				t.Fatal(f)
			}
			if test == "only_sale" && (f.Outcome != "only_sale_observed" || f.UUIDMatch) {
				t.Fatal(f)
			}
			out, _ := json.Marshal(f)
			for _, private := range []string{r.Sale, r.Refund, sampleFN, nativeRegTest, "ТЕСТ", nativeDate, "private"} {
				if strings.Contains(string(out), private) {
					t.Fatal("data leaked")
				}
			}
		})
	}
}

func TestRefundReadRejectsCommandsAndUnboundIDs(t *testing.T) {
	_, ref := refundExample()
	valid, _ := json.Marshal(ref)
	if parsed, ok := readRefundReference(strings.NewReader(string(valid))); !ok || parsed != ref {
		t.Fatal("valid input rejected")
	}
	for _, body := range []string{"", string(valid) + "{}", strings.Replace(string(valid), ref.Sale, ref.Refund, 1), string(valid[:len(valid)-1]) + `,"task":"sell"}`, strings.Repeat(" ", 513) + string(valid)} {
		if _, ok := readRefundReference(strings.NewReader(body)); ok {
			t.Fatal("unsafe input accepted")
		}
	}
}

// Reproduce the no-paper observations without storing real IDs or fiscal data.
type interruptedRefund struct{ *refundFixture }

func (d interruptedRefund) lastJournal() (object, int)          { return nil, 93 }
func (d interruptedRefund) fnRecord(int) (numberedReceipt, int) { return d.refundFixture.fnRecord(45) }

func TestNoPaperKeepsFiscalEvidenceSeparateFromOriginalUUID(t *testing.T) {
	fixture, ref := refundExample()
	fixture.current.active = 2
	d := interruptedRefund{fixture}
	got := reconcileRefund(d, ref)
	if !got.Stable || got.Paper || got.Active != 2 || !got.LastFN || !got.OneRuble || !got.SameDate || !got.SameSign ||
		got.LastNumber != 45 || got.ArchiveNumber != 45 || got.LastKind != 2 || got.ArchiveKind != 3 ||
		got.PriorNumber != 45 || got.PriorFD || got.UUIDMatch || got.FNUUIDMatch || got.FNHasAttribute ||
		got.ReadJournalCode != 93 || got.JournalCode != 199 || got.ByNumberCode != 199 ||
		got.Outcome != "inconsistent_journal" || len(d.docs) != 3 || d.reads != 0 {
		t.Fatal(got)
	}
}

func TestRefundFNAttributeIsCheckedIndependently(t *testing.T) {
	for _, match := range []bool{false, true} {
		fixture, ref := refundExample()
		record, _ := fixture.lastJournal()
		if !match {
			record["1084"].(object)["1086"] = ref.Sale
		}
		fixture.change = func(tags object) {
			if tags["1040"] == float64(45) {
				for _, key := range []string{"1084", "1054", "1042", "1020", "1031", "1059"} {
					tags[key] = record[key]
				}
			}
		}
		got := reconcileRefund(interruptedRefund{fixture}, ref)
		if got.FNUUIDMatch != match || !got.FNHasAttribute || got.LastFN != match || got.UUIDMatch || got.Outcome == "refund_registered" {
			t.Fatal(got)
		}
	}
}
