package agent

import (
	"time"

	fptr "atol.ru/drivers10/fptr"
)

// FNDT_OFD_EXCHANGE_STATUS reads the FN. It neither prints an exchange
// report nor restarts the operator's transport. Missing values stay absent.
func (d *usbDriver) ofdStatus() object {
	f := d.f
	if f.ResetParams() != nil {
		return nil
	}
	f.SetParam(fptr.LIBFPTR_PARAM_FN_DATA_TYPE, fptr.LIBFPTR_FNDT_OFD_EXCHANGE_STATUS)
	if f.FnQueryData() != nil || !f.IsParamAvailable(fptr.LIBFPTR_PARAM_DOCUMENTS_COUNT) {
		return nil
	}
	count := f.GetParamInt(fptr.LIBFPTR_PARAM_DOCUMENTS_COUNT)
	var first, observed time.Time
	var number uint
	if count > 0 && f.IsParamAvailable(fptr.LIBFPTR_PARAM_DOCUMENT_NUMBER) {
		number = f.GetParamInt(fptr.LIBFPTR_PARAM_DOCUMENT_NUMBER)
	}
	if count > 0 && f.IsParamAvailable(fptr.LIBFPTR_PARAM_DATE_TIME) {
		first = f.GetParamDateTime(fptr.LIBFPTR_PARAM_DATE_TIME)
		if f.ResetParams() == nil {
			f.SetParam(fptr.LIBFPTR_PARAM_DATA_TYPE, fptr.LIBFPTR_DT_DATE_TIME)
			if f.QueryData() == nil && f.IsParamAvailable(fptr.LIBFPTR_PARAM_DATE_TIME) {
				observed = f.GetParamDateTime(fptr.LIBFPTR_PARAM_DATE_TIME)
			}
		}
	}
	return ofdFields(count, number, first, observed)
}
