package agent

import (
	"context"
	"testing"
	"testing/synctest"
	"time"
)

// A report may be active when the receipt type is zero. Its fiscal
// registration, shift state and physical output are independent observations.
type interruptedReport struct {
	fakeDevice
	*paperModel
	kind, shift                  string
	number, last                 int
	code, reportCalls, reportFDs int
}

func (d *interruptedReport) receiptClosed() bool {
	return registerIdle(d.state.Receipt, d.state.Document, true)
}
func (d *interruptedReport) call(task object, deadline *time.Time) (object, int) {
	switch task["type"] {
	case "getShiftStatus":
		return object{"shiftStatus": object{"state": d.shift, "number": float64(d.number)}}, 0
	case "getFnStatus":
		return object{"fnStatus": object{"fiscalDocumentNumber": float64(d.last)}}, 0
	case "openShift", "closeShift":
		if task["type"] != d.kind || deadline == nil {
			panic("unrequested shift operation")
		}
		d.reportCalls++
		d.state.Document = 6
		if d.kind == "openShift" {
			d.state.Document = 5
		}
		if d.code != 0 {
			return nil, d.code
		}
		if d.kind == "openShift" {
			d.number++
		}
		d.reportFDs++
		d.last++
		return object{"fiscalParams": object{"fnNumber": d.p.FN, "registrationNumber": d.p.Registration, "fiscalDocumentNumber": float64(d.last), "shiftNumber": float64(d.number), "fiscalDocumentSign": "123456", "fiscalDocumentDateTime": d.fn["1012"]}, "warnings": object{"notPrinted": true}}, 0
	case "sell":
		r, code := d.fakeDevice.call(task, deadline)
		if code == 0 {
			d.last++
			r["fiscalParams"].(object)["fiscalDocumentNumber"] = float64(d.last)
		}
		return r, code
	}
	if deadline != nil {
		panic("unrelated device write")
	}
	return d.fakeDevice.call(task, nil)
}

func reportAtPaperOut(c Command, j Journal, kind, failure string) *interruptedReport {
	model := &paperModel{evidenceDevice: specimen(c.ID, false), path: j.Dir + "/" + c.ID}
	d := &interruptedReport{paperModel: model, kind: kind, last: 181, number: 41, shift: "opened"}
	if kind == "openShift" {
		d.shift = "closed"
		d.last = 180
		d.number = 40
	}
	switch failure {
	case "before_fd":
		d.code = 44
	case "document_open":
		d.code = 82
	}
	return d
}

// Only the test peer changes the register outside the service. In
// particular, no "continue" can turn a pre-FD error into a closed shift.
func (d *interruptedReport) releaseForIndependentSale() {
	d.state.Document = 0
	if d.kind == "openShift" && d.reportFDs == 0 || d.kind == "closeShift" && d.reportFDs == 1 {
		d.number++
		d.last++
	}
	d.shift = "opened"
}

func TestRunInterruptedReportKeepsShiftOperationAndPaperSeparate(t *testing.T) {
	for _, kind := range []string{"openShift", "closeShift"} {
		for _, failure := range []string{"before_fd", "document_open", "after_fd"} {
			t.Run(kind+"/"+failure, func(t *testing.T) {
				synctest.Test(t, func(t *testing.T) {
					a, j := sampleAccess(), Journal{t.TempDir()}
					c, b := sale(t), sale(t)
					c.Request.Tasks = []object{{"type": kind}}
					b.ID, b.Request.UUID = a.ID, a.ID
					d := reportAtPaperOut(c, j, kind, failure)
					*c.Guard.FD, *c.Guard.Shift = d.last, d.number
					invoke := func(ctx context.Context, s string, cmd Command) Reply {
						return j.runJob(ctx, work{s, cmd, cmd.check}, d)
					}
					var saved string
					check := func(r Reply) {
						if r.ID != c.ID || r.Data["uuid"] != c.ID || saved != "" && fingerprint(r) != saved {
							t.Fatal("changed report response")
						}
						saved = fingerprint(r)
						task := r.Data["results"].([]any)[0].(object)
						if d.code != 0 {
							if task["status"] != "error" || task["error"].(object)["code"] != float64(d.code) || d.reportFDs != 0 {
								t.Fatal("unregistered report became success")
							}
						} else if task["status"] != "ready" || task["result"].(object)["warnings"].(object)["notPrinted"] != true || d.reportFDs != 1 {
							t.Fatal("fiscal result implied printing")
						}
					}
					runSession(t, a, j, invoke, exchangeTurn{issue: &c}, exchangeTurn{receive: check, lost: true}, exchangeTurn{receive: check})
					d.state.Paper = true
					d.state.Ready = true
					result := resultOf(c)
					state := Command{ID: a.Public, Device: a.Device, Action: "state", Expires: c.Expires}
					busy := func(r Reply) {
						if r.Data["queueStatus"].(object)["isBlocked"] != true || d.state.Receipt != 0 || d.state.Document == 0 {
							t.Fatal("report mistaken for idle")
						}
					}
					runSession(t, a, Journal{j.Dir}, invoke, exchangeTurn{issue: &result}, exchangeTurn{receive: check, issue: &state}, exchangeTurn{receive: busy}, exchangeTurn{})
					if d.calls != 0 || d.reportCalls != 1 || d.writes != 0 {
						t.Fatal("repeated report or automatic output")
					}
					// A second observation after replacement must still show the active
					// document, including the zero receipt type seen on report 41.
					runSession(t, a, j, invoke, exchangeTurn{issue: &state}, exchangeTurn{receive: busy})
					d.releaseForIndependentSale()
					idle := func(r Reply) {
						if r.Data["queueStatus"].(object)["isBlocked"] != false ||
							r.Data["shiftStatus"].(object)["state"] != "opened" ||
							r.Data["fnStatus"].(object)["fiscalDocumentNumber"] != float64(d.last) {
							t.Fatal("unconfirmed release")
						}
					}
					runSession(t, a, j, invoke, exchangeTurn{issue: &state}, exchangeTurn{receive: idle, issue: &result}, exchangeTurn{receive: check})
					*b.Guard.FD, *b.Guard.Shift = d.last, d.number
					runSession(t, a, j, invoke, exchangeTurn{issue: &b}, exchangeTurn{receive: func(r Reply) {
						if r.Data["uuid"] != b.ID {
							t.Fatal("independent receipt absent")
						}
					}})
					if d.reportCalls != 1 || d.writes != 1 || d.calls != 0 || d.last != *b.Guard.FD+1 {
						t.Fatal("unexpected report, print or receipt count")
					}
					t.Logf("report calls=%d FDs=%d ContinuePrint=%d B calls=%d", d.reportCalls, d.reportFDs, d.calls, d.writes)
				})
			})
		}
	}
}
