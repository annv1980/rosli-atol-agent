package agent

import fptr "atol.ru/drivers10/fptr"

func (d *usbDriver) BeginNonfiscalDocument() error {
	return d.f.BeginNonfiscalDocument()
}

func (d *usbDriver) PrintTestLine(text string) error {
	if err := d.f.ResetParams(); err != nil {
		return err
	}
	d.f.SetParam(fptr.LIBFPTR_PARAM_TEXT, text)
	d.f.SetParam(fptr.LIBFPTR_PARAM_ALIGNMENT, fptr.LIBFPTR_ALIGNMENT_CENTER)
	return d.f.PrintText()
}

func (d *usbDriver) EndNonfiscalDocument() error {
	if err := d.f.ResetParams(); err != nil {
		return err
	}
	return d.f.EndNonfiscalDocument()
}
