package agent

import (
	"bytes"
	"strings"

	fptr "atol.ru/drivers10/fptr"
)

func (d *usbDriver) byGUID(id string) (int, []byte, int) {
	return d.lookupJournal(fptr.LIBFPTR_PARAM_GUID, "{"+strings.ToUpper(id)+"}")
}

func (d *usbDriver) byGUIDBytes(key []byte) (int, []byte, int) {
	return d.lookupJournal(fptr.LIBFPTR_PARAM_GUID, key)
}

func (d *usbDriver) byNumber(fd int) ([]byte, string, int) {
	number, guid, code := d.lookupJournal(fptr.LIBFPTR_PARAM_DOCUMENT_NUMBER, fd)
	if code == 0 && number != fd {
		return nil, "", -1
	}
	var date string
	if code == 0 && d.f.IsParamAvailable(fptr.LIBFPTR_PARAM_DATE_TIME) {
		date = d.f.GetParamDateTime(fptr.LIBFPTR_PARAM_DATE_TIME).Format("2006-01-02T15:04:05-07:00")
	}
	return guid, date, code
}

func (d *usbDriver) lookupJournal(param int32, value any) (int, []byte, int) {
	f := d.f
	if f.ResetParams() != nil {
		return 0, nil, -1
	}
	f.SetParam(param, value)
	if f.FindDocumentInJournal() != nil {
		return 0, nil, driverCode(f)
	}
	if !f.IsParamAvailable(fptr.LIBFPTR_PARAM_DOCUMENT_NUMBER) || !f.IsParamAvailable(fptr.LIBFPTR_PARAM_GUID) {
		return 0, nil, -1
	}
	// Copy the GUID before ResetParams on the next query.
	return int(f.GetParamInt(fptr.LIBFPTR_PARAM_DOCUMENT_NUMBER)), bytes.Clone(f.GetParamByteArray(fptr.LIBFPTR_PARAM_GUID)), 0
}
