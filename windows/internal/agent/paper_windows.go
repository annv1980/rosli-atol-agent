package agent

import fptr "atol.ru/drivers10/fptr"

// CheckDocumentClosed refers to the same live driver that processed the
// fiscal call. Never infer this flag from a fresh child after a restart.
func (d *usbDriver) interrupted() bool {
	printed, closed := d.documentPrint()
	return closed && !printed
}

func (d *usbDriver) documentPrint() (printed, closed bool) {
	f := d.f
	if f.CheckDocumentClosed() != nil || !f.IsParamAvailable(fptr.LIBFPTR_PARAM_DOCUMENT_CLOSED) ||
		!f.GetParamBool(fptr.LIBFPTR_PARAM_DOCUMENT_CLOSED) || !f.IsParamAvailable(fptr.LIBFPTR_PARAM_DOCUMENT_PRINTED) {
		return false, false
	}
	return f.GetParamBool(fptr.LIBFPTR_PARAM_DOCUMENT_PRINTED), true
}

func (d *usbDriver) printer() (printerState, bool) {
	var s printerState
	f := d.f
	receipt, document, ok := d.readTypes()
	if !ok || !f.IsParamAvailable(fptr.LIBFPTR_PARAM_BLOCKED) || f.GetParamBool(fptr.LIBFPTR_PARAM_BLOCKED) {
		return s, false
	}
	s.Receipt, s.Document = receipt, document
	if receipt != 0 {
		if f.ResetParams() != nil {
			return s, false
		}
		f.SetParam(fptr.LIBFPTR_PARAM_DATA_TYPE, fptr.LIBFPTR_DT_RECEIPT_STATE)
		if f.QueryData() != nil || !f.IsParamAvailable(fptr.LIBFPTR_PARAM_RECEIPT_TYPE) ||
			f.GetParamInt(fptr.LIBFPTR_PARAM_RECEIPT_TYPE) != receipt ||
			!f.IsParamAvailable(fptr.LIBFPTR_PARAM_RECEIPT_NUMBER) || !f.IsParamAvailable(fptr.LIBFPTR_PARAM_DOCUMENT_NUMBER) ||
			!f.IsParamAvailable(fptr.LIBFPTR_PARAM_RECEIPT_SUM) {
			return s, false
		}
		s.ReceiptCounter = f.GetParamInt(fptr.LIBFPTR_PARAM_RECEIPT_NUMBER)
		s.DocumentCounter = f.GetParamInt(fptr.LIBFPTR_PARAM_DOCUMENT_NUMBER)
		s.Total = f.GetParamDouble(fptr.LIBFPTR_PARAM_RECEIPT_SUM)
	}
	if f.ResetParams() != nil {
		return s, false
	}
	f.SetParam(fptr.LIBFPTR_PARAM_DATA_TYPE, fptr.LIBFPTR_DT_PRINTER_STATUS)
	if f.QueryData() != nil || !f.IsParamAvailable(fptr.LIBFPTR_PARAM_RECEIPT_PAPER_PRESENT) {
		return s, false
	}
	s.Paper = f.GetParamBool(fptr.LIBFPTR_PARAM_RECEIPT_PAPER_PRESENT)
	for _, flag := range []int{
		fptr.LIBFPTR_PARAM_PRINTER_CONNECTION_LOST, fptr.LIBFPTR_PARAM_COVER_OPENED,
		fptr.LIBFPTR_PARAM_PRINTER_OVERHEAT, fptr.LIBFPTR_PARAM_CUT_ERROR,
		fptr.LIBFPTR_PARAM_POWER_OVER_VOLTAGE, fptr.LIBFPTR_PARAM_PAPER_JAM,
		fptr.LIBFPTR_PARAM_PRINTER_ERROR, fptr.LIBFPTR_PARAM_PRINT_IN_PROGRESS,
		fptr.LIBFPTR_PARAM_PRINTER_IN_TEST_MODE, fptr.LIBFPTR_PARAM_PRINTER_SERVICE_CONNECTION_LOST,
	} {
		if !f.IsParamAvailable(flag) {
			return s, false
		}
		if f.GetParamBool(flag) {
			return s, false
		}
	}
	s.Ready = s.Paper
	return s, true
}

func (d *usbDriver) continuePrint() bool {
	return d.f.ResetParams() == nil && d.f.ContinuePrint() == nil
}
