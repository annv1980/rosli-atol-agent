package agent

import (
	"encoding/binary"
	"fmt"
	"strconv"
	"strings"

	fptr "atol.ru/drivers10/fptr"
)

func (d *usbDriver) position() (position, bool) {
	v, reason := readDevice(d, "", "", true)
	if reason != "" {
		return position{}, false
	}
	status := v["deviceStatus"].(object)
	if status["fnFiscal"] != true || status["fnPresent"] != true {
		return position{}, false
	}
	var p position
	p.Serial, _ = v["deviceInfo"].(object)["serial"].(string)
	p.FN, _ = v["fnInfo"].(object)["serial"].(string)
	p.Registration, _ = v["registration"].(object)["device"].(object)["registrationNumber"].(string)
	shift, _ := v["shiftStatus"].(object)["number"].(float64)
	fd, _ := v["fnStatus"].(object)["fiscalDocumentNumber"].(float64)
	p.FD, p.Shift = int(fd), int(shift)
	return p, len(p.FN) == 16 && len(p.Registration) == 16 && float64(p.FD) == fd && float64(p.Shift) == shift
}

func (d *usbDriver) archive(fd int) (object, bool) {
	f := d.f
	if f.ResetParams() != nil {
		return nil, false
	}
	f.SetParam(fptr.LIBFPTR_PARAM_RECORDS_TYPE, fptr.LIBFPTR_RT_FN_DOCUMENT_TLVS)
	f.SetParam(fptr.LIBFPTR_PARAM_DOCUMENT_NUMBER, fd)
	return d.tags(0)
}

func (d *usbDriver) journal() (object, int) {
	f := d.f
	if f.ResetParams() != nil {
		return nil, -1
	}
	if f.GetLastDocumentJournal() != nil {
		return nil, driverCode(f)
	}
	if !f.IsParamAvailable(fptr.LIBFPTR_PARAM_TLV_LIST) {
		return nil, -1
	}
	data := f.GetParamByteArray(fptr.LIBFPTR_PARAM_TLV_LIST)
	if len(data) < 5 || binary.LittleEndian.Uint16(data) != fptr.LIBFPTR_FN_DOC_RECEIPT || int(binary.LittleEndian.Uint16(data[2:])) != len(data)-4 {
		return nil, -1
	}
	if f.ResetParams() != nil {
		return nil, -1
	}
	f.SetParam(fptr.LIBFPTR_PARAM_RECORDS_TYPE, fptr.LIBFPTR_RT_PARSE_COMPLEX_ATTR)
	f.SetParam(fptr.LIBFPTR_PARAM_TAG_VALUE, data[4:])
	tags, ok := d.tags(-1)
	if !ok {
		return nil, -1
	}
	return tags, 0
}

// The SDK enumerates FN and journal TLVs with the same record API.
// Reject duplicate identity fields, partial reads and unsupported types.
func (d *usbDriver) tags(parent int) (out object, ok bool) {
	f := d.f
	if f.BeginReadRecords() != nil {
		return nil, false
	}
	id := f.GetParamString(fptr.LIBFPTR_PARAM_RECORDS_ID)
	defer func() {
		f.SetParam(fptr.LIBFPTR_PARAM_RECORDS_ID, id)
		if f.EndReadRecords() != nil {
			ok = false
		}
	}()
	if id == "" || parent == 0 && (!f.IsParamAvailable(fptr.LIBFPTR_PARAM_FN_DOCUMENT_TYPE) || f.GetParamInt(fptr.LIBFPTR_PARAM_FN_DOCUMENT_TYPE) != fptr.LIBFPTR_FN_DOC_RECEIPT) {
		return nil, false
	}
	out = object{}
	for n := 0; n < 256; n++ {
		f.SetParam(fptr.LIBFPTR_PARAM_RECORDS_ID, id)
		if f.ReadNextRecord() != nil {
			return out, f.ErrorCode() == fptr.LIBFPTR_ERROR_NO_MORE_DATA
		}
		if !f.IsParamAvailable(fptr.LIBFPTR_PARAM_TAG_NUMBER) {
			return nil, false
		}
		tag := int(f.GetParamInt(fptr.LIBFPTR_PARAM_TAG_NUMBER))
		if parent == 1084 {
			if tag != 1085 && tag != 1086 {
				continue
			}
		} else {
			switch tag {
			case 1012, 1020, 1037, 1038, 1040, 1041, 1042, 1054, 1077, 1084:
			default:
				continue
			}
		}
		key := strconv.Itoa(tag)
		const value = fptr.LIBFPTR_PARAM_TAG_VALUE
		if _, seen := out[key]; seen || !f.IsParamAvailable(value) || !f.IsParamAvailable(fptr.LIBFPTR_PARAM_TAG_TYPE) {
			return nil, false
		}
		switch f.GetParamInt(fptr.LIBFPTR_PARAM_TAG_TYPE) {
		case fptr.LIBFPTR_TAG_TYPE_STLV:
			if tag != 1084 {
				return nil, false
			}
			data := f.GetParamByteArray(value)
			f.SetParam(fptr.LIBFPTR_PARAM_RECORDS_TYPE, fptr.LIBFPTR_RT_PARSE_COMPLEX_ATTR)
			f.SetParam(value, data)
			pair, valid := d.tags(tag)
			if !valid {
				return nil, false
			}
			out[key] = pair
		case fptr.LIBFPTR_TAG_TYPE_BYTE, fptr.LIBFPTR_TAG_TYPE_UINT_16, fptr.LIBFPTR_TAG_TYPE_UINT_32:
			out[key] = float64(f.GetParamInt(value))
		case fptr.LIBFPTR_TAG_TYPE_VLN, fptr.LIBFPTR_TAG_TYPE_FVLN:
			out[key] = f.GetParamDouble(value)
		case fptr.LIBFPTR_TAG_TYPE_STRING:
			out[key] = strings.TrimSpace(f.GetParamString(value))
		case fptr.LIBFPTR_TAG_TYPE_ARRAY:
			out[key] = fmt.Sprintf("%X", f.GetParamByteArray(value))
		case fptr.LIBFPTR_TAG_TYPE_UNIX_TIME:
			out[key] = f.GetParamDateTime(value).Format("2006-01-02T15:04:05-07:00")
		default:
			return nil, false
		}
	}
	return nil, false
}
