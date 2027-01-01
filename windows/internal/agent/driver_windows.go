package agent

import (
	"encoding/json"
	"fmt"
	"strconv"
	"time"

	fptr "atol.ru/drivers10/fptr"
	"golang.org/x/sys/windows"
)

// The service is tied to the same x64 distribution as its Go SDK.
// Only this child process opens USB. No settings from the cloud select a DLL,
// COM port, script, device path or command name.
type usbDriver struct{ f *fptr.IFptr }

func openUSB() (*usbDriver, string) {
	p, err := windows.KnownFolderPath(windows.FOLDERID_ProgramFiles, 0)
	if err != nil {
		return nil, "program_files"
	}
	path := DriverPath(p)
	if VerifyDriver(path) != nil {
		return nil, "driver_hash"
	}
	f, err := fptr.NewWithPath(path)
	if err != nil {
		return nil, "driver_load"
	}
	if f.Version() != f.WrapperVersion() {
		f.Destroy()
		return nil, "driver_version"
	}
	f.SetSingleSetting(fptr.LIBFPTR_SETTING_MODEL, strconv.Itoa(fptr.LIBFPTR_MODEL_ATOL_AUTO))
	f.SetSingleSetting(fptr.LIBFPTR_SETTING_PORT, strconv.Itoa(fptr.LIBFPTR_PORT_USB))
	// Report the exact failing SDK method. No settings from the driver or
	// free-form descriptions belong in the service ledger.
	failed := func(stage string, err error) (*usbDriver, string) {
		code := -1
		if cause, ok := err.(*fptr.Error); ok {
			code = cause.ErrorCode
		}
		f.Destroy()
		return nil, fmt.Sprintf("usb_%s_%d", stage, code)
	}
	if err := f.ApplySingleSettings(); err != nil {
		return failed("settings", err)
	}
	if err := f.Open(); err != nil {
		return failed("open", err)
	}
	return &usbDriver{f}, ""
}

func (d *usbDriver) close() { d.f.Close(); d.f.Destroy() }

func (d *usbDriver) fiscalState(expected, id string, includeVersions bool) (object, string) {
	return readFiscalState(d.f, expected, id, includeVersions)
}

func driverCode(f *fptr.IFptr) int {
	if c := f.ErrorCode(); c > 0 {
		return c
	}
	return -1
}

func (d *usbDriver) receiptClosed() bool {
	return registerIdle(d.readTypes())
}

func (d *usbDriver) readTypes() (receipt, document uint, available bool) {
	f := d.f
	read := func(kind, param int) (uint, bool) {
		if f.ResetParams() != nil {
			return 0, false
		}
		f.SetParam(fptr.LIBFPTR_PARAM_DATA_TYPE, kind)
		if f.QueryData() != nil || !f.IsParamAvailable(param) {
			return 0, false
		}
		return f.GetParamInt(param), true
	}
	receipt, ok := read(fptr.LIBFPTR_DT_RECEIPT_STATE, fptr.LIBFPTR_PARAM_RECEIPT_TYPE)
	if !ok {
		return 0, 0, false
	}
	document, ok = read(fptr.LIBFPTR_DT_STATUS, fptr.LIBFPTR_PARAM_DOCUMENT_TYPE)
	return receipt, document, ok
}

func (d *usbDriver) call(task object, documentDeadline *time.Time) (object, int) {
	f := d.f
	data, err := json.Marshal(task)
	if err != nil || f.ResetParams() != nil {
		return nil, -1
	}
	// Only documents carry a deadline. Verify it again after ValidateJson.
	if documentDeadline != nil {
		f.SetParam(fptr.LIBFPTR_PARAM_JSON_DATA, string(data))
		if f.ValidateJson() != nil {
			return nil, driverCode(f)
		}
		// The SDK's printFnDocument script starts with cancelReceipt.
		// Check both document types again after validation, on this handle.
		if task["type"] == "printFnDocument" && !d.receiptClosed() {
			return nil, -1
		}
		if f.ResetParams() != nil {
			return nil, driverCode(f)
		}
		if task["type"] == "nonFiscal" {
			return printNonFiscal(d, task, *documentDeadline)
		}
	}
	f.SetParam(fptr.LIBFPTR_PARAM_JSON_DATA, string(data))
	if documentDeadline != nil && !documentDeadline.After(time.Now()) {
		return nil, -1
	}
	if f.ProcessJson() != nil {
		return nil, driverCode(f)
	}
	return driverJSON(f.GetParamString(fptr.LIBFPTR_PARAM_JSON_DATA))
}
