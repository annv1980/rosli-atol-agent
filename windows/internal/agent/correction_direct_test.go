package agent

import (
	"fmt"
	"os"
	"testing"
	"time"
)

// Synthetic positions exercise the wire format with training-only guards.
func directCorrection(t *testing.T) Command {
	t.Helper()
	raw, err := os.ReadFile("testdata/correction_ffd12.json")
	if err != nil {
		t.Fatal(err)
	}
	b := trainingCorrection(t)
	b.Request = nil
	if err := decode(raw, &b.Request); err != nil || b.Request == nil || b.ID != b.Request.UUID || len(b.Request.Tasks) != 1 {
		t.Fatal("invalid B request")
	}
	return b
}

func TestDirectCorrectionPositionsStayBehindTrainingGate(t *testing.T) {
	b := directCorrection(t)
	task := b.Request.Tasks[0]
	items := task["items"].([]any)
	if task["type"] != "sellCorrection" || task["correctionBaseDate"] != "2026.12.22" || len(items) != 3 || task["total"] != 1400.0 {
		t.Fatal("expected the original correction date, three wire positions and 140000 minor units")
	}
	for i, w := range []struct {
		quantity, price, amount float64
		tax                     string
	}{{1.25, 320, 400, "vat5"}, {2, 333.33, 666.66, "vat22"}, {1, 333.34, 333.34, "vat22"}} {
		line := items[i].(object)
		if line["quantity"] != w.quantity || line["price"] != w.price || line["amount"] != w.amount || line["tax"].(object)["type"] != w.tax {
			t.Fatalf("changed quantity, rounding or tax for position %d", i)
		}
	}
	j := Journal{t.TempDir()}
	if r := j.execute(t.Context(), sampleAccess(), b, noDevice(t)); fingerprint(r) != fingerprint(invalid(b.ID)) {
		t.Fatal("formatting a correction cannot open the direct write path")
	}
}

// SDK 10.10.9.0 json_getFnInfo.js maps ffdVersion to DEVICE_FFD_VERSION,
// fnFfdVersion to FN_FFD_VERSION. Read through the production projection as
// well, to detect when it can distinguish these cases.
type correctionVersions struct {
	fakeDevice
	kkt, fn, registered string
}

func (d *correctionVersions) call(q object, deadline *time.Time) (object, int) {
	if deadline != nil {
		panic("version probe cannot write")
	}
	r, code := d.fakeDevice.call(q, deadline)
	switch q["type"] {
	case "getDeviceInfo", "getFnInfo":
		name := "deviceInfo"
		if q["type"] == "getFnInfo" {
			name = "fnInfo"
		}
		v := r[name].(object)
		v["ffdVersion"] = d.kkt
		if d.fn != "" {
			v["fnFfdVersion"] = d.fn
		}
	case "getRegistrationInfo":
		r["device"].(object)["ffdVersion"] = d.registered
	}
	return r, code
}

// Use the three direct readings independently, before the lossy projection.
func (d *correctionVersions) readsFFD12() bool {
	info, _ := d.call(object{"type": "getFnInfo"}, nil)
	device, _ := d.call(object{"type": "getDeviceInfo"}, nil)
	registration, _ := d.call(object{"type": "getRegistrationInfo"}, nil)
	return device["deviceInfo"].(object)["ffdVersion"] == "1.2" &&
		info["fnInfo"].(object)["fnFfdVersion"] == "1.2" &&
		registration["device"].(object)["ffdVersion"] == "1.2"
}

func TestDirectCorrectionMustDistinguishTheFNVersion(t *testing.T) {
	for _, version := range []string{"1.0", "1.05", "1.1", "1.2", "", "unknown"} {
		d := &correctionVersions{kkt: "1.2", fn: version, registered: "1.05"}
		state, reason := readDevice(d, sampleAccess().Serial, "rosli", true)
		if reason != "" {
			t.Fatal(reason)
		}
		fn := state["fnInfo"].(object)
		reported, ok := fn["fnFfdVersion"]
		_, misleading := fn["ffdVersion"]
		if misleading || ok != (version != "" && version != "unknown") || ok && reported != version ||
			state["deviceInfo"].(object)["ffdVersion"] != "1.2" || state["registration"].(object)["device"].(object)["ffdVersion"] != "1.05" {
			t.Fatalf("mixed KKT, FN or registration versions for FN %q", version)
		}
	}
}

// Synthetic numbered FN records and independently retained expectations
// for opening FD 7 and the two already confirmed sales. A and B have no
// such confirmation. No submission method is available on this model.
type correctionHistory struct {
	versions correctionVersions
	known    map[int]string
	docs     map[int]object
	journal  *evidenceDevice
}

func numberedCorrectionHistory(t *testing.T, b Command) *correctionHistory {
	t.Helper()
	h := &correctionHistory{versions: correctionVersions{kkt: "1.2", fn: "1.2", registered: "1.2"},
		known: map[int]string{}, docs: map[int]object{}, journal: specimen(b.ID, false)}
	for fd := 7; fd <= 9; fd++ {
		v := object{"1040": float64(fd), "1041": b.Guard.FN, "1037": b.Guard.Registration, "1038": float64(3), "short": false,
			"1209": float64(4), "1077": fmt.Sprintf("%012X", 123446+fd), "fiscalDocumentType": "openShift"}
		if fd > 7 {
			v["fiscalDocumentType"] = "receipt"
			v["1054"], v["1020"], v["1042"] = float64(1), float64(1400), float64(fd-7)
		}
		h.known[fd] = fingerprint(v)
		h.docs[fd] = v
	}
	fn := correctionTLV(t)
	delete(fn, "qr") // project only the TLVs used by the direct comparison
	fn["1020"] = float64(1400)
	h.docs[10] = fn
	h.journal.documentDate = fn["1012"].(string)
	return h
}

func (h *correctionHistory) completeToGuard(b Command) bool {
	if !h.versions.readsFFD12() || len(h.known) != b.Correction.FD-7+1 || h.docs[7]["fiscalDocumentType"] != "openShift" {
		return false
	}
	for fd := 7; fd <= b.Correction.FD; fd++ {
		fn := h.docs[fd]
		if fn["short"] != false || fn["1040"] != float64(fd) || fn["1209"] != float64(4) ||
			fn["1041"] != b.Guard.FN || fn["1037"] != b.Guard.Registration ||
			fn["1038"] != float64(b.Correction.Shift) || h.known[fd] != fingerprint(fn) {
			return false
		}
	}
	return true
}

// Observe the snapshot again after loss of the reply. A matching B may be
// visible even when the previous history or the current interval has gaps.
// These are separate observations and cannot grant permission to write.
func TestDirectCorrectionHistoryAfterLostAnswer(t *testing.T) {
	b, a := directCorrection(t), sale(t).ID
	total := b.Request.Tasks[0]["total"].(float64)
	for _, fault := range []string{"exact_B", "FN_version", "KKT_version", "registered_version", "opening",
		"version_tag", "missing_sale", "external_before_B", "late_A", "foreign_B", "external_after_B", "missing_later_FD", "moving_head"} {
		t.Run(fault, func(t *testing.T) {
			h := numberedCorrectionHistory(t, b)
			d := h.journal
			wantComplete, wantStable := true, true
			want := correctionFacts{linkedFD: 10}
			switch fault {
			case "FN_version":
				h.versions.fn = "1.05"
				wantComplete = false
			case "KKT_version":
				h.versions.kkt = "1.05"
				wantComplete = false
			case "registered_version":
				h.versions.registered = ""
				wantComplete = false
			case "opening":
				delete(h.docs, 7)
				wantComplete = false
			case "version_tag":
				delete(h.docs[8], "1209")
				wantComplete = false
			case "missing_sale":
				delete(h.docs, 8)
				wantComplete = false
			case "external_before_B":
				h.docs[9]["fiscalDocumentType"] = "receiptCorrection"
				wantComplete = false
			case "late_A":
				d = specimen(a, false)
				d.documentDate = h.docs[10]["1012"].(string)
				h.docs[10]["fiscalDocumentType"] = "receipt"
				h.docs[10]["1042"] = float64(3)
				want = correctionFacts{}
			case "foreign_B":
				d = specimen(sampleAccess().ID, false)
				d.documentDate = h.docs[10]["1012"].(string)
				want = correctionFacts{unlinkedCorrections: 1}
			case "external_after_B":
				d.p.FD = 11
				v := correctionTLV(t)
				delete(v, "qr")
				v["1040"], v["1077"], v["1020"] = float64(11), "00000001E241", total
				h.docs[11] = v
				want.unlinkedCorrections = 1
			case "missing_later_FD":
				d.p.FD = 11
				want.gaps = 1
			case "moving_head":
				d.move = true
				wantStable = false
			}
			start, ok := d.position()
			complete := h.completeToGuard(b)
			late, hasA := locateReceipt(d, a)
			facts := observeCorrections(b, total, d, h.docs)
			end, done := d.position()
			if !ok || !done || (start == end) != wantStable || complete != wantComplete || facts != want ||
				hasA != (fault == "late_A") || hasA && late.FD != 10 {
				t.Fatalf("complete=%t stable=%t late A=%t B=%+v", complete, start == end, hasA, facts)
			}
		})
	}
}
