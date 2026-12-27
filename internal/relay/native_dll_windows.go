//go:build atol_native

package relay

import (
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strconv"

	fptr "atol.ru/drivers10/fptr"
	"golang.org/x/sys/windows"
)

// The lab image is tied to the same x64 distribution as its Go SDK.
// Only this child process opens USB. No settings from the cloud select a DLL,
// COM port, script, device path or command name.
type usbDriver struct{ f *fptr.IFptr }

func openUSB() (*usbDriver, string) {
	p, err := windows.KnownFolderPath(windows.FOLDERID_ProgramFiles, 0)
	if err != nil {
		return nil, "program_files"
	}
	path := filepath.Join(p, "ATOL", "Drivers10", "KKT", "bin", "fptr10.dll")
	data, err := os.ReadFile(path)
	if err != nil || fmt.Sprintf("%x", sha256.Sum256(data)) != "00420d5ecc3c4a1a96196c08bac8ebe3c509356071adefd8673c42f0627a0795" {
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
	if f.ApplySingleSettings() != nil || f.Open() != nil {
		why := fmt.Sprintf("usb_open_%d", f.ErrorCode())
		f.Destroy()
		return nil, why
	}
	return &usbDriver{f}, ""
}

func (d *usbDriver) close() { d.f.Close(); d.f.Destroy() }

func driverCode(f *fptr.IFptr) int {
	if c := f.ErrorCode(); c > 0 {
		return c
	}
	return -1
}

func (d *usbDriver) call(task object, start func()) (object, int) {
	f := d.f
	data, err := json.Marshal(task)
	if err != nil || f.ResetParams() != nil {
		return nil, -1
	}
	// Validate exactly the JSON that will reach ProcessJson. Only the
	// document path supplies a start callback, after the durable intent.
	if start != nil {
		f.SetParam(fptr.LIBFPTR_PARAM_JSON_DATA, string(data))
		if f.ValidateJson() != nil {
			return nil, driverCode(f)
		}
		if f.ResetParams() != nil {
			return nil, driverCode(f)
		}
	}
	f.SetParam(fptr.LIBFPTR_PARAM_JSON_DATA, string(data))
	if start != nil {
		start()
	}
	if f.ProcessJson() != nil {
		return nil, driverCode(f)
	}
	return driverJSON(f.GetParamString(fptr.LIBFPTR_PARAM_JSON_DATA))
}

func driverJSON(data string) (object, int) {
	var out object
	if len(data) > maxExchange || json.Unmarshal([]byte(data), &out) != nil || len(out) == 0 {
		return nil, -1
	}
	return out, 0
}

func (d *usbDriver) receiptType() (int, int) {
	f := d.f
	if f.ResetParams() != nil {
		return -1, driverCode(f)
	}
	f.SetParam(fptr.LIBFPTR_PARAM_DATA_TYPE, fptr.LIBFPTR_DT_RECEIPT_STATE)
	if f.QueryData() != nil {
		return -1, driverCode(f)
	}
	return int(f.GetParamInt(fptr.LIBFPTR_PARAM_RECEIPT_TYPE)), 0
}

// FindDocumentInJournal accepts exactly one search key. The output is a
// document number in the register journal, never a proof of printing.
func (d *usbDriver) find(guid string) (int, int) {
	f := d.f
	if f.ResetParams() != nil {
		return 0, driverCode(f)
	}
	f.SetParam(fptr.LIBFPTR_PARAM_GUID, guid)
	if f.FindDocumentInJournal() != nil {
		c := driverCode(f)
		if c == fptr.LIBFPTR_ERROR_RECORD_NOT_FOUND_IN_JOURNAL || c == fptr.LIBFPTR_ERROR_NO_DOCUMENTS_FOUND_IN_JOURNAL {
			return 0, 0
		}
		return 0, c
	}
	n := int(f.GetParamInt(fptr.LIBFPTR_PARAM_DOCUMENT_NUMBER))
	if n < 1 {
		return 0, -1
	}
	return n, 0
}

// Built-in exec_getFiscalDocumentResult.js of this exact release, invoked
// only after matching the last document by GUID and checking the FN.
func (d *usbDriver) recoverFD(fd int) (object, int) {
	f := d.f
	if f.ResetParams() != nil {
		return nil, driverCode(f)
	}
	args, _ := json.Marshal(object{"fiscalDocumentNumber": fd, "recovery": true})
	f.SetParam(fptr.LIBFPTR_PARAM_SCRIPT_NAME, "getFiscalDocumentResult")
	f.SetParam(fptr.LIBFPTR_PARAM_SCRIPT_PARAMS, string(args))
	if f.ExecDriverScriptById() != nil {
		return nil, driverCode(f)
	}
	return driverJSON(f.GetParamString(fptr.LIBFPTR_PARAM_SCRIPT_RESULT))
}
