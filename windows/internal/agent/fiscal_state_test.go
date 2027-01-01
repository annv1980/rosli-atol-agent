//go:build windows || atol_sdk_test

package agent

import (
	"reflect"
	"testing"
	"testing/synctest"
	"time"

	fptr "atol.ru/drivers10/fptr"
)

type stateStep struct {
	fn     bool
	kind   int
	fields map[int]any
}

type stateSDK struct {
	t              *testing.T
	steps          []stateStep
	values         map[int]any
	kind           int
	fn             bool
	count, failure int
}

func (f *stateSDK) ResetParams() error { f.values, f.kind = nil, -1; return nil }
func (f *stateSDK) SetParam(param int32, value any) {
	if f.kind != -1 || param != fptr.LIBFPTR_PARAM_DATA_TYPE && param != fptr.LIBFPTR_PARAM_FN_DATA_TYPE {
		f.t.Fatal("parameters not reset")
	}
	f.fn, f.kind = param == fptr.LIBFPTR_PARAM_FN_DATA_TYPE, value.(int)
}
func (f *stateSDK) QueryData() error   { return f.query(false) }
func (f *stateSDK) FnQueryData() error { return f.query(true) }
func (f *stateSDK) query(fn bool) error {
	f.count++
	if f.count > len(f.steps) {
		f.t.Fatal("extra SDK request")
	}
	step := f.steps[f.count-1]
	if fn != f.fn || fn != step.fn || f.kind != step.kind {
		f.t.Fatalf("unexpected SDK query at %d", f.count)
	}
	if f.count == f.failure {
		return errResponse
	}
	f.values = step.fields
	return nil
}
func (f *stateSDK) IsParamAvailable(k int) bool { _, ok := f.values[k]; return ok }
func (f *stateSDK) GetParamString(k int) string { return f.values[k].(string) }
func (f *stateSDK) GetParamBool(k int) bool     { return f.values[k].(bool) }
func (f *stateSDK) GetParamInt(k int) uint      { return f.values[k].(uint) }

func stateSteps(shift uint) []stateStep {
	return []stateStep{
		{false, fptr.LIBFPTR_DT_STATUS, map[int]any{
			fptr.LIBFPTR_PARAM_SERIAL_NUMBER: "000123", fptr.LIBFPTR_PARAM_MODEL_NAME: "11F", fptr.LIBFPTR_PARAM_UNIT_VERSION: "1.2.3",
		}},
		{true, fptr.LIBFPTR_FNDT_FFD_VERSIONS, map[int]any{fptr.LIBFPTR_PARAM_DEVICE_FFD_VERSION: uint(105), fptr.LIBFPTR_PARAM_FN_FFD_VERSION: uint(120)}},
		{true, fptr.LIBFPTR_FNDT_FN_INFO, map[int]any{fptr.LIBFPTR_PARAM_SERIAL_NUMBER: "1111111111111111", fptr.LIBFPTR_PARAM_FN_MEMORY_OVERFLOW: false}},
		{false, fptr.LIBFPTR_DT_SHIFT_STATE, map[int]any{fptr.LIBFPTR_PARAM_SHIFT_NUMBER: uint(3), fptr.LIBFPTR_PARAM_SHIFT_STATE: shift}},
		{true, fptr.LIBFPTR_FNDT_LAST_DOCUMENT, map[int]any{fptr.LIBFPTR_PARAM_DOCUMENT_NUMBER: uint(9)}},
		{true, fptr.LIBFPTR_FNDT_REG_INFO, map[int]any{1037: "2222222222222222", 1018: "1234567890  ", 1062: uint(55), 1209: uint(105), 1002: true, 1048: "private"}},
		{false, fptr.LIBFPTR_DT_RECEIPT_STATE, map[int]any{fptr.LIBFPTR_PARAM_RECEIPT_TYPE: uint(0)}},
		{false, fptr.LIBFPTR_DT_STATUS, map[int]any{
			fptr.LIBFPTR_PARAM_SERIAL_NUMBER: "000123", fptr.LIBFPTR_PARAM_DOCUMENT_TYPE: uint(0), fptr.LIBFPTR_PARAM_DOCUMENT_NUMBER: uint(999),
			fptr.LIBFPTR_PARAM_FN_PRESENT: true, fptr.LIBFPTR_PARAM_FN_FISCAL: true, fptr.LIBFPTR_PARAM_RECEIPT_PAPER_PRESENT: true,
			fptr.LIBFPTR_PARAM_BLOCKED: false, fptr.LIBFPTR_PARAM_COVER_OPENED: false,
		}},
	}
}

func TestFiscalStateFields(t *testing.T) {
	for n, name := range []string{"closed", "opened", "expired"} {
		sdk := &stateSDK{t: t, steps: stateSteps(uint(n))}
		got, reason := readFiscalState(sdk, "000123", "rosli", true)
		want := object{
			"deviceId": "rosli", "device": object{"id": "rosli", "isActive": true},
			"deviceInfo":  object{"serial": "000123", "modelName": "11F", "firmwareVersion": "1.2.3", "ffdVersion": "1.05"},
			"fnInfo":      object{"serial": "1111111111111111", "fnFfdVersion": "1.2", "warnings": object{"memoryOverflow": false}},
			"fnStatus":    object{"fiscalDocumentNumber": float64(9)},
			"shiftStatus": object{"number": float64(3), "state": name},
			"registration": object{"device": object{"registrationNumber": "2222222222222222", "ffdVersion": "1.05", "offlineMode": true},
				"organization": object{"vatin": "1234567890  ", "taxationTypes": []any{"osn", "usnIncome", "usnIncomeOutcome", "esn", "patent"}}},
			"deviceStatus": object{"coverOpened": false, "blocked": false, "fnFiscal": true, "fnPresent": true, "paperPresent": true},
			"queueStatus":  object{"number": 0, "isBlocked": false},
		}
		if reason != "" || sdk.count != 8 || !reflect.DeepEqual(got, want) {
			t.Fatalf("state mismatch %s: %v", reason, got)
		}
	}
}

func TestFiscalStateVersionsAndRegistrationAreIndependent(t *testing.T) {
	for version, want := range map[uint]string{100: "1.0", 105: "1.05", 110: "1.1", 120: "1.2"} {
		sdk := &stateSDK{t: t, steps: stateSteps(1)}
		sdk.steps[5].fields[1209] = version
		delete(sdk.steps[5].fields, 1002)
		delete(sdk.steps[2].fields, fptr.LIBFPTR_PARAM_FN_MEMORY_OVERFLOW)
		got, reason := readFiscalState(sdk, "000123", "rosli", true)
		if reason != "" || sdk.count != 8 {
			t.Fatalf("unexpected reads for %s", want)
		}
		reg := got["registration"].(object)["device"].(object)
		fn := got["fnInfo"].(object)
		if reg["ffdVersion"] != want || got["deviceInfo"].(object)["ffdVersion"] != "1.05" || fn["fnFfdVersion"] != "1.2" {
			t.Fatal("mixed device, registration and FN versions")
		}
		if reg["offlineMode"] != nil || fn["warnings"] != nil {
			t.Fatal("inferred missing values")
		}
	}
}

func TestFiscalStateFailures(t *testing.T) {
	for i := 1; i <= 8; i++ {
		sdk := &stateSDK{t: t, steps: stateSteps(1), failure: i}
		want := "unavailable"
		if i == 6 {
			want = "registration_timeout"
		}
		if data, reason := readFiscalState(sdk, "000123", "rosli", true); data != nil || reason != want || sdk.count != i {
			t.Fatalf("query %d: %s", i, reason)
		}
	}
	for i, step := range stateSteps(1) {
		if i == 0 || i == 1 || i == 2 || i == 5 {
			continue
		}
		for k := range step.fields {
			if i == 7 && (k == fptr.LIBFPTR_PARAM_SERIAL_NUMBER || k == fptr.LIBFPTR_PARAM_DOCUMENT_NUMBER) {
				continue
			}
			sdk := &stateSDK{t: t, steps: stateSteps(1)}
			delete(sdk.steps[i].fields, k)
			if data, reason := readFiscalState(sdk, "000123", "rosli", true); data != nil || reason != "unavailable" {
				t.Fatalf("missing parameter %d treated as zero", k)
			}
		}
	}
}

type stateRegister struct {
	*sessionRegister
	sdk *stateSDK
}

func (d *stateRegister) fiscalState(serial, id string, includeVersions bool) (object, string) {
	return readFiscalState(d.sdk, serial, id, includeVersions)
}

func expectedSessionReads(kind string, first, second []stateStep) []stateStep {
	steps := first
	for _, step := range second {
		if kind == "sell" && step.fn && step.kind == fptr.LIBFPTR_FNDT_FFD_VERSIONS {
			continue
		}
		steps = append(steps, step)
	}
	return steps
}

func TestFiscalStateBeforeWrite(t *testing.T) {
	for _, kind := range []string{"sell", "openShift", "closeShift"} {
		cases := []string{
			"ok", "fd", "fn", "serial", "registration", "receipt", "document", "paper", "shift", "expired",
			"tax", "empty_taxes", "tax_retained", "overflow", "warning_unavailable", "invalid_inn", "valid_inn", "ffd_changed", "connection",
		}
		if kind == "sell" {
			cases = append(cases, "tax_removed", "missing_requested_tax")
		}
		for _, fault := range cases {
			t.Run(kind+"/"+fault, func(t *testing.T) {
				synctest.Test(t, func(t *testing.T) {
					a, state, doc := sessionCommands(t, kind)
					j := Journal{t.TempDir()}
					shift := uint(1)
					if kind == "openShift" {
						shift = 0
					}
					second := stateSteps(shift)
					write := fault == "ok"
					reason := "invalid_response"
					switch fault {
					case "fd":
						second[4].fields[fptr.LIBFPTR_PARAM_DOCUMENT_NUMBER] = uint(10)
					case "fn":
						second[2].fields[fptr.LIBFPTR_PARAM_SERIAL_NUMBER] = "3333333333333333"
					case "overflow":
						second[2].fields[fptr.LIBFPTR_PARAM_FN_MEMORY_OVERFLOW] = true
					case "warning_unavailable":
						delete(second[2].fields, fptr.LIBFPTR_PARAM_FN_MEMORY_OVERFLOW)
						write = true
					case "serial":
						second[7].fields[fptr.LIBFPTR_PARAM_SERIAL_NUMBER] = "999999"
						reason = "wrong_device"
					case "registration":
						second[5].fields[1037] = "3333333333333333"
					case "invalid_inn":
						second[5].fields[1018] = "123456789X  "
					case "valid_inn":
						second[5].fields[1018] = "123456789012"
						write = true
					case "ffd_changed":
						// No version gate for ordinary sales or shifts.
						second[1].fields[fptr.LIBFPTR_PARAM_DEVICE_FFD_VERSION] = uint(120)
						second[5].fields[1209] = uint(120)
						write = true
					case "receipt":
						second[6].fields[fptr.LIBFPTR_PARAM_RECEIPT_TYPE] = uint(1)
					case "document":
						second[7].fields[fptr.LIBFPTR_PARAM_DOCUMENT_TYPE] = uint(1)
					case "paper":
						second[7].fields[fptr.LIBFPTR_PARAM_RECEIPT_PAPER_PRESENT] = false
					case "shift":
						second[3].fields[fptr.LIBFPTR_PARAM_SHIFT_NUMBER] = uint(4)
					case "expired":
						second[3].fields[fptr.LIBFPTR_PARAM_SHIFT_STATE] = uint(fptr.LIBFPTR_SS_EXPIRED)
						write = kind == "closeShift"
					case "tax":
						second[5].fields[1062] = uint(8)
						reason = "registration_timeout"
					case "empty_taxes":
						second[5].fields[1062] = uint(0)
					case "tax_removed":
						second[5].fields[1062] = uint(fptr.LIBFPTR_TT_OSN)
					case "missing_requested_tax":
						delete(doc.Request.Tasks[0], "taxationType")
					case "tax_retained":
						second[5].fields[1062] = uint(fptr.LIBFPTR_TT_USN_INCOME)
						write = true
					case "connection":
						reason = "registration_timeout"
					}
					sdk := &stateSDK{t: t, steps: expectedSessionReads(kind, stateSteps(shift), second)}
					reads := len(sdk.steps)
					if reason == "registration_timeout" {
						// No receipt or final status read follows a registration failure.
						reads -= 2
					}
					if fault == "connection" {
						sdk.failure = reads
					}
					if write {
						reason = ""
					}
					d := &stateRegister{&sessionRegister{kind: kind}, sdk}
					invoke := testDriverPipe(t, j, func() printingDevice { return d })
					start := time.Now()
					runSession(t, a, j, invoke, exchangeTurn{issue: &state}, exchangeTurn{issue: &doc, receive: func(r Reply) {
						if r.ID != state.ID || r.Error != "" || sdk.count != 8 {
							t.Fatal("state was not read")
						}
					}}, exchangeTurn{receive: func(r Reply) {
						if (r.Data["uuid"] == doc.ID) != write || r.Error != reason || sdk.count != reads {
							t.Fatalf("unexpected result %q after %d queries", r.Error, sdk.count)
						}
					}})
					if write {
						if d.base.writes != 1 || !d.called.Equal(start) {
							t.Fatal("incomplete or delayed operation")
						}
					} else if d.base.writes != 0 {
						t.Fatal("document reached device")
					}
					if d.reads != 0 {
						t.Fatal("expanded JSON reads in paired command")
					}
				})
			})
		}
	}
}
