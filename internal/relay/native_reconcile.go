package relay

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
)

// This is an offline observation of a single training shift. It is not a
// service command, a substitute for a server result or a print confirmation.
type refundReference struct {
	Shift, SaleFD int
	Sale, Refund  string
}

func readRefundReference(in io.Reader) (refundReference, bool) {
	var ref refundReference
	b, err := io.ReadAll(io.LimitReader(in, 513))
	if err != nil || len(b) > 512 {
		return ref, false
	}
	dec := json.NewDecoder(bytes.NewReader(b))
	dec.DisallowUnknownFields()
	ok := dec.Decode(&ref) == nil && dec.Decode(new(any)) == io.EOF &&
		ref.Shift > 0 && ref.Shift <= 65535 && ref.SaleFD > 1 && ref.SaleFD < 1<<31 &&
		uuidPattern.MatchString(ref.Sale) && uuidPattern.MatchString(ref.Refund) && ref.Sale != ref.Refund
	return ref, ok
}

// The narrow adapter cannot execute a task, close a shift, cancel,
// continue printing, run a script or dispatch WebRequests.
type refundReader interface {
	emulatorRecords
	observation() (refundObservation, string)
	fnRecord(int) (numberedReceipt, int)
	fnLast() (lastReceipt, int)
	find(string) (int, int)
	findByNumber(int) int
}

type refundObservation struct {
	serial, fn, reg           string
	shift, fd, count, active  int
	paper, coverOpen, blocked bool
}

type refundFacts struct {
	FNHasAttribute, FNUUIDMatch             bool
	ByNumberCode                            int
	Shift, FD, Count, Active                int
	Paper, CoverOpen, Blocked               bool
	PriorFD, LastFN, UUIDMatch, Stable      bool
	PriorNumber, PriorKind, PriorCode       int
	ArchiveNumber, ArchiveKind, ArchiveCode int
	LastNumber, LastKind, LastCode          int
	OneRuble, SameDate, SameSign, SaleUUID  bool
	JournalCode, LookupFD, ReadJournalCode  int
	FNCheck, JournalCheck, Outcome          string
}

func reconcileRefund(d refundReader, ref refundReference) refundFacts {
	f := refundFacts{}
	fail := func(why string) refundFacts { f.Outcome = why; return f }
	before, why := d.observation()
	if why != "" {
		return fail(why)
	}
	f.Shift, f.FD, f.Count, f.Active = before.shift, before.fd, before.count, before.active
	f.Paper, f.CoverOpen, f.Blocked = before.paper, before.coverOpen, before.blocked
	if before.shift != ref.Shift || before.count < 1 || before.count > 2 || before.fd != ref.SaleFD+before.count-1 {
		return fail("unexpected_shift_or_counters")
	}
	s := nativeSnapshot{fn: before.fn, reg: before.reg, shift: before.shift, last: before.fd}
	last := nativeJob{Index: 1, ID: ref.Sale}
	expected := 0
	if before.count == 2 {
		last = nativeJob{Index: 2, ID: ref.Refund}
		expected = before.fd
	}
	f.compareLast(d, s, last, ref)
	if before.count == 2 {
		// This is a separate cross-check. Its failure must not mask
		// the observations of the requested refund above.
		s.last = ref.SaleFD
		prior, c := d.fnRecord(ref.SaleFD)
		f.PriorNumber, f.PriorKind, f.PriorCode = prior.fd, prior.kind, c
		f.PriorFD = c == 0 && prior.kind == 3 && prior.fd == ref.SaleFD && s.checkFNRecord(d, nativeJob{Index: 1, ID: ref.Sale}, prior.summary) == ""
	}
	after, why := d.observation()
	if why != "" {
		return fail("final_" + why)
	}
	if before != after {
		return fail("changed_during_read")
	}
	f.Stable = true
	switch {
	case !f.LastFN:
		return fail("inconsistent_fn")
	case !journalConsistent(f.LookupFD, f.JournalCode, expected):
		return fail("inconsistent_guid_lookup")
	case f.JournalCheck != "":
		return fail("inconsistent_journal")
	case after.active != 0:
		return fail("active_receipt")
	case before.count == 1:
		return fail("only_sale_observed")
	case !f.PriorFD:
		return fail("prior_unverified")
	default:
		f.Outcome = "refund_registered"
	}
	return f
}

func (f *refundFacts) compareLast(d refundReader, s nativeSnapshot, j nativeJob, ref refundReference) {
	recent, c := d.fnLast()
	f.LastNumber, f.LastKind, f.OneRuble, f.LastCode = recent.fd, recent.kind, recent.oneRuble, c
	record, c := d.fnRecord(s.last)
	f.ArchiveNumber, f.ArchiveKind, f.ArchiveCode = record.fd, record.kind, c
	f.SameDate = record.summary.date != "" && record.summary.date == recent.summary.date
	f.SameSign = record.summary.sign != "" && record.summary.sign == recent.summary.sign
	tlv, tagCode := d.receiptRecords(s.last)
	if tagCode != 0 {
		f.FNCheck = fmt.Sprintf("fn_tags_%d", tagCode)
	} else {
		f.FNHasAttribute = tlv["1084"] != nil
		f.FNUUIDMatch = matchesTrainingID(tlv, ref.Refund)
		f.FNCheck = s.compareFNTags(tlv, j, recent.summary)
	}
	f.LastFN = f.LastCode == 0 && f.ArchiveCode == 0 && record.fd == s.last && record.kind == 3 && recent.matches(record, j.Index) && f.FNCheck == ""
	f.LookupFD, f.JournalCode = d.find(atolGUID(ref.Refund))
	f.ByNumberCode = d.findByNumber(s.last)
	tags, code := d.lastJournal()
	f.ReadJournalCode = code
	if code != 0 {
		f.JournalCheck = fmt.Sprintf("last_journal_%d", code)
		return
	}
	f.UUIDMatch = matchesTrainingID(tags, ref.Refund)
	f.SaleUUID = matchesTrainingID(tags, ref.Sale)
	f.JournalCheck = s.compareJournalRecord(tags, j, recent.summary)
}
