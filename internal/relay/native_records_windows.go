//go:build atol_native

package relay

import (
	"encoding/binary"
	"fmt"
	"strconv"
	"strings"
	"time"

	fptr "atol.ru/drivers10/fptr"
)

// getLastDocumentJournal returns a TLV list. Require a single complete
// receipt and let the driver parse the attributes of its value.
func (d *usbDriver) lastJournal() (object, int) {
	f := d.f
	if f.ResetParams() != nil || f.GetLastDocumentJournal() != nil {
		return nil, driverCode(f)
	}
	b := f.GetParamByteArray(fptr.LIBFPTR_PARAM_TLV_LIST)
	if len(b) < 5 || binary.LittleEndian.Uint16(b) != fptr.LIBFPTR_FN_DOC_RECEIPT || int(binary.LittleEndian.Uint16(b[2:])) != len(b)-4 {
		return nil, -7
	}
	if f.ResetParams() != nil {
		return nil, driverCode(f)
	}
	f.SetParam(fptr.LIBFPTR_PARAM_RECORDS_TYPE, fptr.LIBFPTR_RT_PARSE_COMPLEX_ATTR)
	f.SetParam(fptr.LIBFPTR_PARAM_TAG_VALUE, b[4:])
	tags, c := d.readTags(-1)
	if c == 0 {
		tags["fiscalDocumentType"] = "receipt"
	}
	return tags, c
}

// ATOL's read_fn_document and parse_stlv examples. Let the DLL decode the
// types. Discard all tags except those needed by the two approved receipts.
func (d *usbDriver) receiptRecords(fd int) (object, int) {
	f := d.f
	if f.ResetParams() != nil {
		return nil, driverCode(f)
	}
	f.SetParam(fptr.LIBFPTR_PARAM_RECORDS_TYPE, fptr.LIBFPTR_RT_FN_DOCUMENT_TLVS)
	f.SetParam(fptr.LIBFPTR_PARAM_DOCUMENT_NUMBER, fd)
	return d.readTags(0)
}

func (d *usbDriver) readTags(parent int) (tags object, code int) {
	f := d.f
	if f.BeginReadRecords() != nil {
		return nil, driverCode(f)
	}
	id := f.GetParamString(fptr.LIBFPTR_PARAM_RECORDS_ID)
	defer func() {
		f.SetParam(fptr.LIBFPTR_PARAM_RECORDS_ID, id)
		if f.EndReadRecords() != nil && code == 0 {
			code = driverCode(f)
		}
	}()
	tags = object{}
	if parent == 0 {
		tags["kind"] = f.GetParamInt(fptr.LIBFPTR_PARAM_FN_DOCUMENT_TYPE)
	}
	for i := 0; i < 256; i++ {
		f.SetParam(fptr.LIBFPTR_PARAM_RECORDS_ID, id)
		if f.ReadNextRecord() != nil {
			if f.ErrorCode() == fptr.LIBFPTR_ERROR_NO_MORE_DATA {
				return tags, 0
			}
			return tags, driverCode(f)
		}
		n := int(f.GetParamInt(fptr.LIBFPTR_PARAM_TAG_NUMBER))
		if !selectedTag(parent, n) {
			continue
		}
		key := strconv.Itoa(n)
		if _, ok := tags[key]; ok {
			return tags, -n
		}
		kind := f.GetParamInt(fptr.LIBFPTR_PARAM_TAG_TYPE)
		const v = fptr.LIBFPTR_PARAM_TAG_VALUE
		switch kind {
		case fptr.LIBFPTR_TAG_TYPE_STLV:
			if parent > 0 || n != 1084 && n != 1059 {
				return nil, -4
			}
			data := f.GetParamByteArray(v)
			f.SetParam(fptr.LIBFPTR_PARAM_RECORDS_TYPE, fptr.LIBFPTR_RT_PARSE_COMPLEX_ATTR)
			f.SetParam(v, data)
			nested, c := d.readTags(n)
			if c != 0 {
				return tags, c
			}
			tags[key] = nested
			if n == 1059 {
				tags[key] = []any{nested}
			}
		case fptr.LIBFPTR_TAG_TYPE_BYTE, fptr.LIBFPTR_TAG_TYPE_UINT_16, fptr.LIBFPTR_TAG_TYPE_UINT_32, fptr.LIBFPTR_TAG_TYPE_BITS:
			tags[key] = float64(f.GetParamInt(v))
		case fptr.LIBFPTR_TAG_TYPE_VLN, fptr.LIBFPTR_TAG_TYPE_FVLN:
			tags[key] = f.GetParamDouble(v)
		case fptr.LIBFPTR_TAG_TYPE_UNIX_TIME:
			tags[key] = f.GetParamDateTime(v).Format(time.RFC3339)
		case fptr.LIBFPTR_TAG_TYPE_ARRAY:
			tags[key] = fmt.Sprintf("%X", f.GetParamByteArray(v))
		case fptr.LIBFPTR_TAG_TYPE_STRING:
			tags[key] = strings.TrimSpace(f.GetParamString(v))
		default:
			return nil, -5
		}
	}
	return nil, -6
}

func selectedTag(parent, n int) bool {
	switch parent {
	case 1084:
		return n == 1085 || n == 1086
	case 1059:
		return n == 1030 || n == 1023 || n == 1079 || n == 1043
	case 0, -1:
		switch n {
		case 1012, 1020, 1031, 1037, 1038, 1040, 1041, 1042, 1054, 1059, 1077, 1081, 1084, 1215, 1216, 1217:
			return true
		}
	}
	return false
}

func (d *usbDriver) fnRecord(fd int) (numberedReceipt, int) {
	f := d.f
	if f.ResetParams() != nil {
		return numberedReceipt{}, driverCode(f)
	}
	f.SetParam(fptr.LIBFPTR_PARAM_FN_DATA_TYPE, fptr.LIBFPTR_FNDT_DOCUMENT_BY_NUMBER)
	f.SetParam(fptr.LIBFPTR_PARAM_DOCUMENT_NUMBER, fd)
	if f.FnQueryData() != nil {
		return numberedReceipt{}, driverCode(f)
	}
	return numberedReceipt{fd: int(f.GetParamInt(fptr.LIBFPTR_PARAM_DOCUMENT_NUMBER)), kind: int(f.GetParamInt(fptr.LIBFPTR_PARAM_FN_DOCUMENT_TYPE)),
		summary: d.summaryFields()}, 0
}

func (d *usbDriver) fnLast() (lastReceipt, int) {
	f := d.f
	if f.ResetParams() != nil {
		return lastReceipt{}, driverCode(f)
	}
	f.SetParam(fptr.LIBFPTR_PARAM_FN_DATA_TYPE, fptr.LIBFPTR_FNDT_LAST_RECEIPT)
	if f.FnQueryData() != nil {
		return lastReceipt{}, driverCode(f)
	}
	return lastReceipt{fd: int(f.GetParamInt(fptr.LIBFPTR_PARAM_DOCUMENT_NUMBER)), kind: int(f.GetParamInt(fptr.LIBFPTR_PARAM_RECEIPT_TYPE)),
		oneRuble: f.GetParamDouble(fptr.LIBFPTR_PARAM_RECEIPT_SUM) == 1, summary: d.summaryFields()}, 0
}

func (d *usbDriver) summaryFields() nativeReceipt {
	return nativeReceipt{strings.TrimLeft(d.f.GetParamString(fptr.LIBFPTR_PARAM_FISCAL_SIGN), "0"), d.f.GetParamDateTime(fptr.LIBFPTR_PARAM_DATE_TIME).Format(time.RFC3339)}
}

func (d *usbDriver) lastSummary(fd, index int) (nativeReceipt, int) {
	r, code := d.fnRecord(fd)
	if code != 0 {
		return nativeReceipt{}, code
	}
	if r.fd != fd || r.kind != fptr.LIBFPTR_FN_DOC_RECEIPT {
		return nativeReceipt{}, -10
	}
	last, code := d.fnLast()
	if code != 0 {
		return nativeReceipt{}, code
	}
	if !last.matches(r, index) {
		return nativeReceipt{}, -11
	}
	return r.summary, 0
}
