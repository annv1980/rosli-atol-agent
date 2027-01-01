package agent

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"
)

type printStub struct {
	stop  string
	trace []string
}

func (d *printStub) step(name string) error {
	d.trace = append(d.trace, name)
	if d.stop == name {
		return errors.New("simulated device error")
	}
	return nil
}
func (d *printStub) BeginNonfiscalDocument() error { return d.step("begin") }
func (d *printStub) PrintTestLine(s string) error  { return d.step(s) }
func (d *printStub) EndNonfiscalDocument() error   { return d.step("end") }
func (d *printStub) receiptClosed() bool {
	if len(d.trace) == 0 {
		return true
	}
	return d.step("idle") == nil
}
func (d *printStub) call(task object, deadline *time.Time) (object, int) {
	if deadline == nil && task["type"] == "getDeviceInfo" {
		return object{"deviceInfo": object{"serial": sampleAccess().Serial}}, 0
	}
	return printNonFiscal(d, task, *deadline)
}

func TestNonFiscalNativeCompletionAndLostResponse(t *testing.T) {
	for fail, trace := range map[string]string{
		"": "begin first second end idle", "begin": "begin", "first": "begin first",
		"second": "begin first second", "end": "begin first second end", "idle": "begin first second end idle",
		"malformed": "",
	} {
		t.Run("failure-"+fail, func(t *testing.T) {
			a, c := sampleAccess(), sale(t)
			c.Action, c.Serial, c.Guard = "test_print", a.Serial, nil
			text := func(s string) object { return object{"type": "text", "text": s, "alignment": "center"} }
			second := text("second")
			if fail == "malformed" {
				delete(second, "text")
			}
			c.Request.Tasks[0] = object{"type": "nonFiscal", "items": []any{text("first"), second}}
			j, d := Journal{Dir: t.TempDir()}, &printStub{stop: fail}
			call := func(_ context.Context, s string, cmd Command) Reply { return perform(d, s, cmd) }
			for _, cmd := range []Command{c, resultOf(c), c} {
				r := j.execute(t.Context(), a, cmd, call)
				if strings.Join(d.trace, " ") != trace || r.ID != c.ID ||
					(fail == "" && (r.Data["uuid"] != c.ID || r.Error != "")) ||
					(fail != "" && (r.Data != nil || r.Error != "result_not_found")) {
					t.Fatalf("trace %v, action %s, error %s", d.trace, cmd.Action, r.Error)
				}
			}
		})
	}
}
