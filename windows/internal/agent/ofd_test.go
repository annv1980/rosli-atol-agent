package agent

import (
	"testing"
	"time"
)

type ofdDevice struct {
	fakeDevice
	mode   any
	status object
	reads  int
}

func (d *ofdDevice) call(task object, deadline *time.Time) (object, int) {
	data, code := d.fakeDevice.call(task, deadline)
	if task["type"] == "getRegistrationInfo" && d.mode != nil {
		data["device"].(object)["offlineMode"] = d.mode
	}
	return data, code
}

func (d *ofdDevice) ofdStatus() object {
	d.reads++
	return d.status
}

func TestOFDInspectionIsOptionalAndReadOnly(t *testing.T) {
	saleCommand := sale(t)
	c := Command{ID: saleCommand.ID, Device: saleCommand.Device, Action: "state", Serial: "000123", Expires: saleCommand.Expires}
	d := &ofdDevice{mode: false}
	r := perform(d, c.Serial, c)
	if r.Error != "" || r.Data["ofdStatus"] != nil || d.reads != 1 || r.Data["fnStatus"] == nil {
		t.Fatal("an unsupported OFD query must not invalidate device readings or fabricate zero")
	}
	d.status = ofdFields(0, 98, time.Now(), time.Now())
	r = perform(d, c.Serial, c)
	if status := r.Data["ofdStatus"].(object); len(status) != 1 || status["pending"] != uint(0) || d.reads != 2 {
		t.Fatal("explicit empty queue must not retain an old first document")
	}
	for _, mode := range []any{true, nil, "false"} {
		d.mode = mode
		if result := perform(d, c.Serial, c); result.Error != "" || result.Data["ofdStatus"] != nil {
			t.Fatal("autonomous or unknown mode")
		}
	}
	d.mode = false
	d.openReceipt = true
	perform(d, c.Serial, c)
	d.openReceipt = false
	perform(d, "123", c)
	preflight := c
	preflight.Serial = ""
	perform(d, c.Serial, preflight)
	for _, action := range []string{"inventory", "identify"} {
		preflight.Action, preflight.Serial = action, c.Serial
		perform(d, c.Serial, preflight)
	}
	if d.reads != 2 || d.writes != 0 {
		t.Fatal("unrelated operation entered the OFD reader or printed")
	}
	if result := perform(d, c.Serial, saleCommand); result.Error != "" || d.writes != 1 || d.reads != 2 {
		t.Fatal("OFD monitoring affected an independent operation")
	}
}

func TestOFDClockIsLocalToTheRegister(t *testing.T) {
	first := time.Date(2026, 12, 28, 12, 41, 0, 0, time.FixedZone("KKT", 3600*6))
	status := ofdFields(3, 412, first, first.Add(105*time.Minute))
	if status["firstAt"] != "2026-12-28T12:41:00" || status["observedAt"] != "2026-12-28T14:26:00" ||
		status["pending"] != uint(3) || status["firstNumber"] != uint(412) {
		t.Fatal("unexpected readings", status)
	}
	if data := ofdFields(2, 0, first, first.Add(-time.Hour)); len(data) != 2 || data["observedAt"] != nil {
		t.Fatal("clock regression")
	}
	if data := ofdFields(2, 0, time.Time{}, first); len(data) != 1 {
		t.Fatal("missing clock or number")
	}
}
