package agent

import (
	"context"
	"testing"
	"time"
)

type testPrintDevice struct {
	answer string
	calls  int
}

func (d *testPrintDevice) receiptClosed() bool { return true }
func (d *testPrintDevice) call(task object, deadline *time.Time) (object, int) {
	if deadline == nil && task["type"] == "getDeviceInfo" {
		return object{"deviceInfo": object{"serial": sampleAccess().Serial}}, 0
	}
	d.calls++
	return driverJSON(d.answer)
}
func TestNonFiscalPrintLookupNeverResubmitsAfterLostReply(t *testing.T) {
	for _, tc := range []struct {
		data  string
		ready bool
	}{
		{"", false}, {"{}", false}, {"null", false}, {"invalid", false},
		{`{"error":{"code":96}}`, false}, {`{"status":"error"}`, false},
		{`{"uuid":"other"}`, false}, {`{"warnings":{"notPrinted":true}}`, false},
		{`{"fiscalParams":{}}`, false}, {`{"warnings":{"nonFiscal":true}}`, true},
	} {
		a := sampleAccess()
		c := sale(t)
		c.Action, c.Serial, c.Guard = "test_print", a.Serial, nil
		c.Request.Tasks[0] = object{"type": "nonFiscal", "items": []any{object{"type": "text", "text": "TEST"}}}
		j := Journal{t.TempDir()}
		d := &testPrintDevice{answer: tc.data}
		call := func(_ context.Context, s string, cmd Command) Reply { return perform(d, s, cmd) }
		for _, cmd := range []Command{c, resultOf(c), c} {
			r := j.execute(t.Context(), a, cmd, call)
			if (r.Data != nil && r.Data["uuid"] == c.ID && r.Error == "") != tc.ready || d.calls != 1 {
				t.Fatalf("driver reply %q, action %s, calls %d, error %s", tc.data, cmd.Action, d.calls, r.Error)
			}
		}
	}
}
