package agent

import (
	"context"
	"os"
	"path/filepath"
	"strconv"
	"testing"
	"testing/synctest"
	"time"
)

// Drop the driver's result after the FN counter advances, before perform
// can return fiscalParams. Observe only the actual task sent to the driver.
type lostCorrection struct {
	correctionDevice
	taskDigest    string
	hasParameters bool
}

func (d *lostCorrection) call(task object, deadline *time.Time) (object, int) {
	result, code := d.correctionDevice.call(task, deadline)
	if task["type"] != "sellCorrection" || code != 0 {
		return result, code
	}
	d.taskDigest = fingerprint(task)
	_, d.hasParameters = task["customParameters"]
	return nil, -1
}

func correctionIntentOnly(t *testing.T, j Journal, a Access, id string) {
	t.Helper()
	path := filepath.Join(j.Dir, id)
	i, ok := readIntent(path, a.Public+"/"+a.Serial+"/"+a.Device, id)
	if !ok || i.Digest == "" || i.Receipt != "" || i.unresolved().needsLookup(id) {
		t.Fatal("expected a replay digest without a receipt lookup key")
	}
}

func TestCorrectionLossBeforeAnswerDoesNotReachArchive(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		a, j, b := sampleAccess(), Journal{t.TempDir()}, trainingCorrection(t)
		start := *b.Guard.FD
		d := &lostCorrection{correctionDevice: correctionDevice{successiveSales: successiveSales{last: start}, recorded: true}}
		task := fingerprint(b.Request.Tasks[0])
		reads := 0
		invoke := func(_ context.Context, serial string, cmd Command) Reply {
			if cmd.Action == "recover" {
				reads++
				return unknown(cmd.ID)
			}
			if cmd.Action != "submit" || cmd.Request == nil || cmd.Request.UUID != b.ID || cmd.ID != b.ID {
				t.Fatal("expected only the original correction")
			}
			return perform(d, serial, cmd)
		}
		missing := func(r Reply) { checkCorrectionAnswer(t, b.ID, false, r) }
		runSession(t, a, j, invoke, exchangeTurn{issue: &b}, exchangeTurn{receive: missing})

		if task == "" || d.taskDigest != task || d.hasParameters {
			t.Fatal("review GUID evidence if the USB correction task changes")
		}
		correctionIntentOnly(t, j, a, b.ID)
		path := filepath.Join(j.Dir, b.ID)
		lookup := resultOf(b)
		runSession(t, a, Journal{j.Dir}, invoke, exchangeTurn{issue: &lookup}, exchangeTurn{receive: missing})
		for _, suffix := range []string{".answer", ".recovered"} {
			if _, err := os.Lstat(path + suffix); !os.IsNotExist(err) {
				t.Fatalf("unexpected %s after lost correction result, err=%v", suffix, err)
			}
		}
		if d.corrections != 1 || d.last-start != 1 || reads != 0 {
			t.Fatalf("registration calls=%d new FDs=%d recovery calls=%d", d.corrections, d.last-start, reads)
		}
	})
}

// Projection returned by the supplied json_getFnDocument.js with synthetic
// non-repeatable records. No GUID tag is implied by documentTLV. This FFD 1.2
// fixture is independent of the legacy training submission above.
func correctionTLV(t *testing.T) object {
	t.Helper()
	var response object
	if err := decode([]byte(`{"documentTLV":{"1012":"2026-12-27T15:11:00+03:00","1020":12.5,"1037":"2222222222222222","1038":3,"1040":10,"1041":"1111111111111111","1054":1,"1077":"00000001E240","1209":4,"short":false,"fiscalDocumentType":"receiptCorrection","qr":"t=20261227T1511&s=12.50&fn=1111111111111111&i=10&fp=123456&n=1"}}`), &response); err != nil {
		t.Fatal(err)
	}
	if _, err := completedTask(response); err == nil {
		t.Fatal("an FN read must never become an exchange result")
	}
	return response["documentTLV"].(object)
}

type correctionFacts struct {
	linkedFD, unlinkedCorrections, gaps int
}

// Read-only comparison of the interval *after* the known counter.
// It records observations only. An unknown correction is not proof of B
// or of its absence. The pre-submit history is a separate check.
func observeCorrections(b Command, total float64, d *evidenceDevice, archive map[int]object) correctionFacts {
	var facts correctionFacts
	entry, found := locateReceipt(d, b.ID)
	for fd := b.Correction.FD + 1; fd <= d.p.FD; fd++ {
		fn := archive[fd]
		if fn["short"] != false || fn["1040"] != float64(fd) || fn["1041"] != b.Guard.FN ||
			fn["1037"] != b.Guard.Registration || fn["1038"] != float64(b.Correction.Shift) {
			facts.gaps++
			continue
		}
		if fn["fiscalDocumentType"] != "receiptCorrection" {
			continue
		}
		raw, _ := fn["1077"].(string)
		sign, err := strconv.ParseUint(raw, 16, 48)
		if found && d.p.Serial == b.Correction.Serial && entry.FD == fd && entry.Date == fn["1012"] && fn["1054"] == float64(1) &&
			fn["1020"] == total && fn["1209"] == float64(4) && len(raw) == 12 && err == nil && uint32(sign) != 0 {
			facts.linkedFD = fd
		} else {
			facts.unlinkedCorrections++
		}
	}
	return facts
}

func TestCorrectionJournalAndNumberedFN(t *testing.T) {
	b, original, other := trainingCorrection(t), sale(t).ID, sampleAccess().ID
	unlinked := correctionFacts{unlinkedCorrections: 1}
	gap := correctionFacts{gaps: 1}
	for _, tc := range []struct {
		name string
		want correctionFacts
	}{
		{"exact_B", correctionFacts{linkedFD: 10}},
		{"same_sum_foreign_GUID", unlinked}, {"original_A", unlinked},
		{"wrong_amount", unlinked}, {"missing_sign", unlinked}, {"missing_format", unlinked},
		{"external_without_GUID", unlinked}, {"other_date", unlinked},
		{"wrong_number", gap}, {"short", gap}, {"ordinary_receipt", correctionFacts{}},
		{"after_B_external", correctionFacts{linkedFD: 10, unlinkedCorrections: 1}},
		{"incomplete_range", correctionFacts{linkedFD: 10, gaps: 1}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			// A hypothetical exact key is supplied by the journal model only.
			// It is not created by submitting the training task.
			d, fn := specimen(b.ID, false), correctionTLV(t)
			d.documentDate = fn["1012"].(string)
			archive := map[int]object{10: fn}
			switch tc.name {
			case "same_sum_foreign_GUID":
				d.foreignEcho(t, other)
				d.binaryFault = "foreign_binary"
			case "original_A":
				d.foreignEcho(t, original)
				d.binaryFault = "foreign_binary"
			case "wrong_amount":
				fn["1020"] = 12.51
			case "missing_sign":
				delete(fn, "1077")
			case "missing_format":
				delete(fn, "1209")
			case "external_without_GUID":
				d.guid = ""
			case "other_date":
				d.documentDate = "2026-12-27T15:11:01+03:00"
			case "wrong_number":
				fn["1040"] = float64(11)
			case "short":
				fn["short"] = true
			case "ordinary_receipt":
				fn["fiscalDocumentType"] = "receipt"
			case "after_B_external":
				d.p.FD = 11
				archive[11] = object{"short": false, "fiscalDocumentType": "receiptCorrection", "1040": float64(11),
					"1041": d.p.FN, "1037": d.p.Registration, "1038": float64(3), "1020": 12.5, "1054": float64(1),
					"1077": "00000001E241", "1209": float64(4), "1012": "2026-12-27T15:11:01+03:00"}
			case "incomplete_range":
				d.p.FD = 11
			}
			if got := observeCorrections(b, 12.5, d, archive); got != tc.want {
				t.Fatalf("journal and FN observations %+v, want %+v", got, tc.want)
			}
		})
	}
}
