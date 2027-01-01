package agent

import (
	"context"
	"encoding/json"
	"strings"
	"testing"
	"testing/synctest"
	"time"
)

func copyReceipt(fd int) object {
	doc := specimen(sampleAccess().ID, false).fn
	doc["1040"], doc["short"], doc["fiscalDocumentType"] = float64(fd), false, "receipt"
	doc["1059"] = []any{object{"1030": "Роза", "1023": 1.25, "1079": 10.0, "1043": 12.5, "1199": 6.0, "1214": 4.0, "1212": 1.0}}
	return doc
}

func numberedCopy(t *testing.T, fd, head int) Command {
	c := sale(t)
	*c.Guard.FD = head
	c.Guard.CopyDigest = fingerprint([]any{c.Guard.FN, c.Guard.Registration, fd, 3, 1, 123456, 1, 1250, []any{[]any{"Роза", 1250, 1000, 1250, 6, 4, 1}}})
	c.Request.Tasks = []object{{"type": "printFnDocument", "fiscalDocumentNumber": float64(fd)}}
	return c
}

type copyRegister struct {
	fakeDevice
	fault         string
	reads, prints int
}

func (d *copyRegister) call(q object, deadline *time.Time) (object, int) {
	switch q["type"] {
	case "getFnStatus":
		head := 228.0
		if d.fault == "changed" && d.reads > 0 {
			head++
		}
		return object{"fnStatus": object{"fiscalDocumentNumber": head}}, 0
	case "getDeviceInfo", "getRegistrationInfo":
		res, code := d.fakeDevice.call(q, deadline)
		for _, k := range []string{"deviceInfo", "device"} {
			if v, ok := res[k].(object); ok && (d.fault != "missing_version" || k != "device") {
				v["ffdVersion"] = "1.05"
			}
		}
		return res, code
	case "getFnDocument":
		d.reads++
		if q["fiscalDocumentNumber"] != 226 || deadline != nil || q["withRawData"] != false {
			return nil, -1
		}
		v := copyReceipt(226)
		line := v["1059"].([]any)[0].(object)
		switch d.fault {
		case "report_228":
			v = object{"1040": 228.0, "short": false, "fiscalDocumentType": "closeShift"}
		case "receipt_228":
			v["1040"] = 228.0
		case "report":
			v["fiscalDocumentType"] = "closeShift"
		case "short":
			v["short"] = true
		case "correction":
			v["fiscalDocumentType"] = "receiptCorrection"
		case "return":
			v["1054"] = 2.0
		case "other_fn":
			v["1041"] = "1111111111111112"
		case "other_register":
			v["1037"] = "2222222222222221"
		case "other_shift":
			v["1038"] = 2.0
		case "other_receipt":
			v["1042"] = 2.0
		case "other_sign":
			v["1077"] = "00000001E241"
		case "same_total":
			line["1030"] = "Ирис"
		case "vat":
			line["1199"] = 2.0
		case "price":
			line["1079"] = 10.01
		case "precision":
			line["1023"] = 1.2501
		case "method":
			line["1214"] = 1.0
		case "subject":
			line["1212"] = 2.0
		case "full105", "missing_version", "missing_1209", "null":
			delete(line, "1214")
			if d.fault != "missing_1209" {
				v["1209"] = 2.0
			}
			if d.fault == "null" {
				line["1214"] = nil
			}
		case "paper_job":
			d.openReceipt = true
		case "error":
			return nil, 199
		}
		return object{"documentTLV": v}, 0
	case "printFnDocument":
		d.prints++
		if q["fiscalDocumentNumber"] != 226.0 || deadline == nil || d.fault == "lost" {
			return nil, -1
		}
		if d.fault == "foreign_answer" {
			return object{"uuid": sampleAccess().ID}, 0
		}
		return object{}, 0
	}
	return d.fakeDevice.call(q, deadline)
}

func (d *copyRegister) issue(_ context.Context, serial string, job Command) Reply {
	return perform(d, serial, job)
}

func TestNumberedCopyMustMatchAtStateAndAgainBeforePrint(t *testing.T) {
	for _, fault := range []string{"match", "report_228", "receipt_228", "report", "correction", "short", "return", "other_fn", "other_register",
		"other_shift", "other_receipt", "other_sign", "same_total", "vat", "price", "precision", "method", "subject", "full105", "missing_version",
		"missing_1209", "null", "paper_job", "changed", "error", "lost", "foreign_answer"} {
		t.Run(fault, func(t *testing.T) {
			a, c, j, d := sampleAccess(), numberedCopy(t, 226, 228), Journal{t.TempDir()}, &copyRegister{fault: fault}
			state := Command{Action: "state", ID: a.ID, Device: c.Device, CopyFD: 226, Expires: c.Expires}
			r := j.execute(t.Context(), a, state, d.issue)
			raw, _ := json.Marshal(r)
			want := fault == "match" || fault == "full105" || fault == "lost" || fault == "foreign_answer"
			if (r.Data["service_copy_digest"] == c.Guard.CopyDigest) != want || strings.Contains(string(raw), "Роза") || strings.Contains(string(raw), "documentTLV") {
				t.Fatal("incorrect or unsafe state proof")
			}
			// Even a previously verified submit cannot rely on its earlier read.
			d = &copyRegister{fault: fault}
			first := j.execute(t.Context(), a, c, d.issue)
			for _, cmd := range []Command{c, resultOf(c)} {
				again := (Journal{j.Dir}).execute(t.Context(), a, cmd, noDevice(t))
				if again.ID != c.ID || (again.Data != nil) != (first.Data != nil) {
					t.Fatal("different result on restart")
				}
			}
			if d.reads != 1 || d.writes != 0 || (d.prints == 1) != want || d.prints > 1 || !want && first.Error != "invalid_response" || (fault == "lost" || fault == "foreign_answer") && first.Data != nil {
				t.Fatalf("read=%d print=%d registration=%d error=%s", d.reads, d.prints, d.writes, first.Error)
			}
			t.Logf("requested=226 head=228 reads=%d printFnDocument=%d registrations=%d", d.reads, d.prints, d.writes)
		})
	}
}

func TestCopyClaimSurvivesLostResultAndFullJournalLoss(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		a, c, peer, d := sampleAccess(), numberedCopy(t, 226, 228), &claimPeer{}, &copyRegister{fault: "lost"}
		check := func(r Reply) {
			if r.ID != c.ID || r.Data != nil || r.Stop != "" {
				t.Fatal("unexpected proof")
			}
		}
		for range 2 {
			runWithPeer(t, a, Journal{t.TempDir()}, d.issue, peer, exchangeTurn{issue: &c}, exchangeTurn{receive: check})
		}
		if d.prints != 1 || d.reads != 1 || d.writes != 0 || peer.attempts != 2 {
			t.Fatalf("reads=%d copies=%d claims=%d", d.reads, d.prints, peer.attempts)
		}
	})
}

func TestCopyRejectsLegacyOrIncompleteSubmit(t *testing.T) {
	for _, fault := range []string{"digest", "number", "extra", "negative", "fraction", "wrong_action"} {
		c := numberedCopy(t, 226, 228)
		doc := c.Request.Tasks[0]
		switch fault {
		case "digest":
			c.Guard.CopyDigest = ""
		case "number":
			delete(doc, "fiscalDocumentNumber")
		case "extra":
			doc["total"] = 12.50
		case "negative":
			doc["fiscalDocumentNumber"] = -2.0
		case "fraction":
			doc["fiscalDocumentNumber"] = 226.1
		case "wrong_action":
			c.Request.Tasks = sale(t).Request.Tasks
		}
		if c.validate(sampleAccess()) {
			t.Fatal(fault)
		}
	}
}
