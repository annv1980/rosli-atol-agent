package agent

import (
	"context"
	"os"
	"path/filepath"
	"testing"
)

type paperModel struct {
	*evidenceDevice
	state        printerState
	reason, path string
	calls, polls int
	postReads    int
}

func (d *paperModel) interrupted() bool { return d.reason != "unproven" }
func (d *paperModel) printer() (printerState, bool) {
	d.polls++
	if d.calls > 0 {
		d.postReads++
	}
	if d.reason == "self_resume" || d.reason == "late_resume" && d.polls == 3 {
		d.state.Receipt = 0
		d.state.Document = 0
	}
	return d.state, d.reason != "missing_sensor"
}
func (d *paperModel) continuePrint() bool {
	if _, err := os.Stat(d.path + ".continue"); err != nil {
		panic("unreserved print")
	}
	d.calls++
	if d.reason == "lost_response" {
		return false
	}
	if d.reason != "still_active" {
		d.state.Receipt = 0
		d.state.Document = 0
	}
	return true
}

func TestPaperReplacementNeverReissuesFiscalDocument(t *testing.T) {
	for _, kind := range []string{"sell", "sellReturn"} {
		for _, reason := range []string{"", "no_outage", "self_resume", "late_resume", "wrong_fd", "other_guid", "missing_sensor", "busy", "report", "lost_response", "still_active", "reserved", "199", "changed_sign", "new_document", "new_receipt", "changed_sum"} {
			t.Run(kind+"/"+reason, func(t *testing.T) {
				j := Journal{t.TempDir()}
				a := sampleAccess()
				c := sale(t)
				c.Request.Tasks[0]["type"] = kind
				writes := 0
				j.execute(t.Context(), a, c, func(context.Context, string, Command) Reply { writes++; return unknown(c.ID) })
				dir := filepath.Join(j.Dir, c.ID)
				typ := uint(1)
				if kind == "sellReturn" {
					typ = 2
				}
				d := &paperModel{evidenceDevice: specimen(c.ID, kind == "sellReturn"), state: printerState{Receipt: typ, Document: typ, Total: 12.5, ReceiptCounter: 4, DocumentCounter: 22}, path: dir}
				i := newIntent(a.Public+"/"+a.Serial+"/"+a.Device, c)
				if reason != "no_outage" {
					p, ok := verifyOriginal(d, a.Serial, i)
					if !ok {
						t.Fatal("invalid fixture")
					}
					r := p.reply(c.ID)
					r.Data["results"].([]object)[0]["result"].(object)["warnings"] = object{"notPrinted": true}
					j.recordInterruption(t.Context(), a.Serial, i, r, d)
					if _, err := os.Stat(dir + ".paper"); err != nil {
						t.Fatal("missing initial paper fact")
					}
				}
				d.reason = reason
				d.state.Paper = true
				d.state.Ready = true
				switch reason {
				case "wrong_fd":
					d.p.FD++
				case "other_guid":
					d.guid = a.ID
				case "new_document":
					d.state.DocumentCounter++
				case "new_receipt":
					d.state.ReceiptCounter++
				case "changed_sum":
					d.state.Total++
				case "busy":
					d.state.Ready = false
				case "report":
					d.state.Document = 6
				case "reserved":
					if err := persist(dir+".continue", nil); err != nil {
						t.Fatal(err)
					}
				case "199":
					d.code = 199
				case "changed_sign":
					d.fn["1077"] = "00000001E241"
					d.ej["1077"] = d.fn["1077"]
				}
				got := (Journal{j.Dir}).observePaper(t.Context(), a.Serial, i, d)
				again := (Journal{j.Dir}).observePaper(t.Context(), a.Serial, i, d)
				want := reason == "" || reason == "lost_response" || reason == "still_active"
				if got.Attempted != want || again.Attempted || d.calls > 1 || (d.calls == 1) != want || writes != 1 {
					t.Fatal("unexpected action", d.calls, writes)
				}
				if got.Inactive != (reason == "" || reason == "self_resume") {
					t.Fatal("unsupported print claim")
				}
			})
		}
	}
}

func TestPaperControlCannotBeRequestedByRemoteCommand(t *testing.T) {
	a := sampleAccess()
	for _, action := range []string{"paper", "continue", "recover", "ContinuePrint"} {
		c := resultOf(sale(t))
		c.Action = action
		if c.validate(a) {
			t.Fatal("local child action available remotely")
		}
	}
}
