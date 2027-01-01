//go:build windows || atol_sdk_test

package agent

import fptr "atol.ru/drivers10/fptr"

// The same read-only part of IFptr is exercised offline with the constants
// from the pinned SDK. No ProcessJson, document or print method is available.
type fiscalReader interface {
	ResetParams() error
	SetParam(int32, any)
	QueryData() error
	FnQueryData() error
	IsParamAvailable(int) bool
	GetParamInt(int) uint
	GetParamBool(int) bool
	GetParamString(int) string
}

func queryRegister(f fiscalReader, kind int) bool {
	if f.ResetParams() != nil {
		return false
	}
	f.SetParam(fptr.LIBFPTR_PARAM_DATA_TYPE, kind)
	return f.QueryData() == nil
}

func queryFN(f fiscalReader, kind int) bool {
	if f.ResetParams() != nil {
		return false
	}
	f.SetParam(fptr.LIBFPTR_PARAM_FN_DATA_TYPE, kind)
	return f.FnQueryData() == nil
}

// Mirrors only the fields retained from the six 10.10.9 JSON scripts.
// Each pass starts with identity and ends with fresh receipt and document
// types. No value is reused between the server read and the actual write.
func readFiscalState(f fiscalReader, expected, id string, includeVersions bool) (object, string) {
	if !queryRegister(f, fptr.LIBFPTR_DT_STATUS) {
		return nil, "unavailable"
	}
	s := f.GetParamString(fptr.LIBFPTR_PARAM_SERIAL_NUMBER)
	if !serial.MatchString(s) || s != expected {
		return nil, "wrong_device"
	}
	info := object{"serial": s, "modelName": f.GetParamString(fptr.LIBFPTR_PARAM_MODEL_NAME),
		"firmwareVersion": f.GetParamString(fptr.LIBFPTR_PARAM_UNIT_VERSION)}
	fn := object{}
	// Version metadata goes to the server. The local sale guard checks current
	// registration, FN and FD independently and does not consume these two fields.
	if includeVersions {
		if !queryFN(f, fptr.LIBFPTR_FNDT_FFD_VERSIONS) {
			return nil, "unavailable"
		}
		setFFD(info, "ffdVersion", f.GetParamInt(fptr.LIBFPTR_PARAM_DEVICE_FFD_VERSION))
		setFFD(fn, "fnFfdVersion", f.GetParamInt(fptr.LIBFPTR_PARAM_FN_FFD_VERSION))
	}
	if !queryFN(f, fptr.LIBFPTR_FNDT_FN_INFO) {
		return nil, "unavailable"
	}
	fn["serial"] = f.GetParamString(fptr.LIBFPTR_PARAM_SERIAL_NUMBER)
	if f.IsParamAvailable(fptr.LIBFPTR_PARAM_FN_MEMORY_OVERFLOW) {
		fn["warnings"] = object{"memoryOverflow": f.GetParamBool(fptr.LIBFPTR_PARAM_FN_MEMORY_OVERFLOW)}
	}
	if !queryRegister(f, fptr.LIBFPTR_DT_SHIFT_STATE) || !f.IsParamAvailable(fptr.LIBFPTR_PARAM_SHIFT_NUMBER) ||
		!f.IsParamAvailable(fptr.LIBFPTR_PARAM_SHIFT_STATE) {
		return nil, "unavailable"
	}
	shift := object{"number": float64(f.GetParamInt(fptr.LIBFPTR_PARAM_SHIFT_NUMBER))}
	switch f.GetParamInt(fptr.LIBFPTR_PARAM_SHIFT_STATE) {
	case fptr.LIBFPTR_SS_CLOSED:
		shift["state"] = "closed"
	case fptr.LIBFPTR_SS_OPENED:
		shift["state"] = "opened"
	case fptr.LIBFPTR_SS_EXPIRED:
		shift["state"] = "expired"
	default:
		return nil, "unavailable"
	}
	// DT_STATUS.DOCUMENT_NUMBER is a different counter. Only LAST_DOCUMENT
	// supplies the fiscal number that protects the journal and the claim.
	if !queryFN(f, fptr.LIBFPTR_FNDT_LAST_DOCUMENT) || !f.IsParamAvailable(fptr.LIBFPTR_PARAM_DOCUMENT_NUMBER) {
		return nil, "unavailable"
	}
	last := f.GetParamInt(fptr.LIBFPTR_PARAM_DOCUMENT_NUMBER)
	reg, err := fiscalRegistration(f)
	if err != nil {
		return nil, "registration_timeout"
	}
	status, idle, reason := fiscalSensors(f, expected)
	if reason != "" {
		return nil, reason
	}
	return object{
		"deviceId": id, "device": object{"id": id, "isActive": true},
		"deviceInfo": queryFields("deviceInfo", info), "deviceStatus": status,
		"fnInfo": queryFields("fnInfo", fn), "shiftStatus": shift,
		"fnStatus": object{"fiscalDocumentNumber": float64(last)}, "registration": reg,
		"queueStatus": object{"number": 0, "isBlocked": !idle},
	}, ""
}

func fiscalSensors(f fiscalReader, expected string) (object, bool, string) {
	if !queryRegister(f, fptr.LIBFPTR_DT_RECEIPT_STATE) || !f.IsParamAvailable(fptr.LIBFPTR_PARAM_RECEIPT_TYPE) {
		return nil, false, "unavailable"
	}
	receipt := f.GetParamInt(fptr.LIBFPTR_PARAM_RECEIPT_TYPE)
	if !queryRegister(f, fptr.LIBFPTR_DT_STATUS) || !f.IsParamAvailable(fptr.LIBFPTR_PARAM_DOCUMENT_TYPE) {
		return nil, false, "unavailable"
	}
	if f.GetParamString(fptr.LIBFPTR_PARAM_SERIAL_NUMBER) != expected {
		return nil, false, "wrong_device"
	}
	status := object{}
	for name, param := range map[string]int{
		"fnFiscal": fptr.LIBFPTR_PARAM_FN_FISCAL, "fnPresent": fptr.LIBFPTR_PARAM_FN_PRESENT,
		"paperPresent": fptr.LIBFPTR_PARAM_RECEIPT_PAPER_PRESENT, "coverOpened": fptr.LIBFPTR_PARAM_COVER_OPENED,
		"blocked": fptr.LIBFPTR_PARAM_BLOCKED,
	} {
		if !f.IsParamAvailable(param) {
			return nil, false, "unavailable"
		}
		status[name] = f.GetParamBool(param)
	}
	return status, registerIdle(receipt, f.GetParamInt(fptr.LIBFPTR_PARAM_DOCUMENT_TYPE), true), ""
}

func setFFD(out object, name string, value uint) {
	switch value {
	case fptr.LIBFPTR_FFD_1_0:
		out[name] = "1.0"
	case fptr.LIBFPTR_FFD_1_0_5:
		out[name] = "1.05"
	case fptr.LIBFPTR_FFD_1_1:
		out[name] = "1.1"
	case fptr.LIBFPTR_FFD_1_2:
		out[name] = "1.2"
	}
}

// These are fiscal tags in FNDT_REG_INFO, not driver setting IDs.
// Preserve SDK order and let registrationFields reject unsupported taxes.
func fiscalRegistration(f fiscalReader) (object, error) {
	if !queryFN(f, fptr.LIBFPTR_FNDT_REG_INFO) {
		return nil, errResponse
	}
	dev := object{"registrationNumber": f.GetParamString(1037)}
	if f.IsParamAvailable(1002) {
		dev["offlineMode"] = f.GetParamBool(1002)
	}
	setFFD(dev, "ffdVersion", f.GetParamInt(1209))
	mask := f.GetParamInt(1062)
	taxes := []any{}
	for _, tax := range []struct {
		bit  uint
		name string
	}{
		{fptr.LIBFPTR_TT_OSN, "osn"}, {fptr.LIBFPTR_TT_USN_INCOME, "usnIncome"},
		{fptr.LIBFPTR_TT_USN_INCOME_OUTCOME, "usnIncomeOutcome"}, {fptr.LIBFPTR_TT_ENVD, "envd"},
		{fptr.LIBFPTR_TT_ESN, "esn"}, {fptr.LIBFPTR_TT_PATENT, "patent"},
	} {
		if mask&tax.bit != 0 {
			taxes = append(taxes, tax.name)
		}
	}
	return registrationFields(object{"organization": object{"vatin": f.GetParamString(1018), "taxationTypes": taxes}, "device": dev})
}
