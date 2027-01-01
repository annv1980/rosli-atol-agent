package agent

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"testing/synctest"
	"time"
)

// All calls use the same test register. The initial operation closes in the
// FN while the printer still owns the interrupted receipt.
type interruptedSale struct {
	successiveSales
	*paperModel
	paperJobs int
}

func (d *interruptedSale) receiptClosed() bool { return d.state.Receipt == 0 && d.state.Document == 0 }
func (d *interruptedSale) call(task object, deadline *time.Time) (object, int) {
	data, code := d.successiveSales.call(task, deadline)
	if deadline == nil || code != 0 || d.writes != 1 {
		return data, code
	}
	params, _ := task["customParameters"].([]object)
	if len(params) != 1 || params[0]["id"] != 100 || params[0]["value"] != "{"+strings.ToUpper(d.guid)+"}" {
		return nil, -1
	}
	p := data["fiscalParams"].(object)
	p["shiftNumber"] = float64(d.p.Shift)
	p["fiscalReceiptNumber"] = d.fn["1042"]
	p["fiscalDocumentSign"] = "123456"
	p["fiscalDocumentDateTime"] = d.fn["1012"]
	data["warnings"] = object{"notPrinted": true, "recovered": d.reason == "recovered"}
	kind := uint(1)
	if task["type"] == "sellReturn" {
		kind = 2
	}
	d.state = printerState{Receipt: kind, Document: kind, ReceiptCounter: 4, DocumentCounter: 22, Total: 12.5}
	return data, 0
}

func (d *interruptedSale) child(t *testing.T, j Journal) DeviceCall {
	return func(ctx context.Context, s string, c Command) Reply {
		raw, err := json.Marshal(work{s, c, c.check})
		var job work
		if err != nil || decode(raw, &job) != nil {
			t.Fatal("invalid local job")
		}
		switch c.Action {
		case "paper":
			if c.Request != nil || c.check == nil || c.ID != filepath.Base(d.path) {
				t.Fatal("paper job not linked to A")
			}
			d.paperJobs++
		case "submit", "state":
		default:
			t.Fatal("unexpected device call", c.Action)
		}
		r := j.runJob(ctx, job, d)
		raw, err = json.Marshal(r)
		var got Reply
		if err != nil || decode(raw, &got) != nil {
			t.Fatal("invalid local reply")
		}
		return got
	}
}

func TestRunPaperReplacementTracksOnlyInterruptedOriginal(t *testing.T) {
	for _, kind := range []string{"sell", "sellReturn"} {
		for _, reason := range []string{
			"replacement", "live", "self_resume", "lost_response", "still_active",
			"wrong_guid", "both_foreign", "report", "new_fd", "other_counter",
			"unproven", "recovered", "reserved", "199", "sensor_missing", "busy",
			"sensor_then_ready", "busy_then_ready",
		} {
			t.Run(kind+"/"+reason, func(t *testing.T) {
				synctest.Test(t, func(t *testing.T) { exercisePaper(t, kind, reason) })
			})
		}
	}
}

func exercisePaper(t *testing.T, kind, reason string) {
	a := sampleAccess()
	c, next := sale(t), sale(t)
	c.Request.Tasks[0]["type"] = kind
	next.ID, next.Request.UUID = a.ID, a.ID
	j := Journal{t.TempDir()}
	model := &paperModel{evidenceDevice: specimen(c.ID, kind == "sellReturn"), path: filepath.Join(j.Dir, c.ID)}
	d := &interruptedSale{successiveSales: successiveSales{last: 9}, paperModel: model}
	if reason == "unproven" || reason == "recovered" {
		d.reason = reason
	}
	if reason == "199" {
		d.code = 199
	}
	var answer string
	original := func(r Reply) {
		if r.ID != c.ID || r.Data["uuid"] != c.ID || r.Stop != "" || r.Error != "" {
			t.Fatal("missing receipt A")
		}
		job := r.Data["results"].([]any)[0].(object)
		data := job["result"].(object)
		if job["status"] != "ready" || data["warnings"].(object)["notPrinted"] != true || data["fiscalParams"].(object)["fiscalDocumentNumber"] != float64(10) {
			t.Fatal("unexpected print claim")
		}
		if answer != "" && answer != fingerprint(r) {
			t.Fatal("changed original receipt")
		}
		answer = fingerprint(r)
	}
	replace := func() {
		d.reason = reason
		d.state.Paper = true
		d.state.Ready = true
		switch reason {
		case "both_foreign":
			d.foreignEcho(t, next.ID)
		case "wrong_guid":
			d.guid = a.ID
		case "report":
			d.state.Receipt = 0
			d.state.Document = 6
		case "new_fd":
			d.p.FD++
			d.last++
		case "other_counter":
			d.state.DocumentCounter++
		case "reserved":
			if err := persist(d.path+".continue", nil); err != nil {
				t.Fatal(err)
			}
		case "sensor_missing", "sensor_then_ready":
			d.reason = "missing_sensor"
		case "busy", "busy_then_ready":
			d.state.Ready = false
		}
	}
	turns := []exchangeTurn{{issue: &c}, {receive: original, lost: true}, {receive: original}, {}, {}}
	if reason == "live" {
		turns[3].advance = replace
	}
	runSession(t, a, j, d.child(t, j), turns...)
	armed := reason != "unproven" && reason != "199" && reason != "recovered"
	if _, err := os.Stat(d.path + ".paper"); (err == nil) != armed {
		t.Fatal("wrong interruption evidence")
	}
	if armed && (d.paperJobs < 1 || reason != "live" && d.calls != 0) || !armed && d.paperJobs != 0 {
		t.Fatal("did not wait for missing paper")
	}
	transient := reason == "sensor_then_ready" || reason == "busy_then_ready"
	if reason != "live" {
		replace()
		// Pending work on this device still needs an answer on every poll.
		state := Command{ID: a.Public, Action: "state", Device: a.Device, Expires: c.Expires}
		runSession(t, a, Journal{j.Dir}, d.child(t, j), exchangeTurn{issue: &state}, exchangeTurn{receive: func(r Reply) {
			if r.ID != state.ID || r.Data["queueStatus"].(object)["isBlocked"] != true {
				t.Fatal("busy register treated as idle")
			}
			if transient {
				if d.calls != 0 {
					t.Fatal("premature continuation")
				}
				d.state.Ready = true
				d.reason = ""
			}
		}}, exchangeTurn{})
	}
	resumed := reason == "replacement" || reason == "live" || transient
	want := resumed || reason == "lost_response" || reason == "still_active"
	if d.writes != 1 || d.calls > 1 || (d.calls == 1) != want || want && d.postReads == 0 {
		t.Fatal("wrong attempts or missing post-read", d.writes, d.calls, d.postReads)
	}
	if d.receiptClosed() != (resumed || reason == "self_resume") {
		t.Fatal("incorrect device state after attempt")
	}
	if reason == "report" || reason == "other_counter" {
		if _, err := os.Stat(d.path + ".paper.end"); err != nil {
			t.Fatal("other active document left a resumable watch")
		}
	}
	runSession(t, a, Journal{j.Dir}, d.child(t, j), exchangeTurn{}, exchangeTurn{})
	if (d.calls == 1) != want || d.calls > 1 {
		t.Fatal("restart retried paper")
	}
	// The independent sale is offered only after the register is actually free.
	d.state = printerState{Paper: true, Ready: true}
	*next.Guard.FD = d.last
	expectedFD := d.last + 1
	query := resultOf(c)
	runSession(t, a, Journal{j.Dir}, d.child(t, j), exchangeTurn{issue: &query}, exchangeTurn{receive: original, issue: &next}, exchangeTurn{receive: func(r Reply) {
		if r.ID != next.ID || r.Data["uuid"] != next.ID || r.Data["results"].([]any)[0].(object)["result"].(object)["fiscalParams"].(object)["fiscalDocumentNumber"] != float64(expectedFD) {
			t.Fatal("B not delivered")
		}
	}})
	if d.writes != 2 || d.last != expectedFD || d.calls > 1 {
		t.Fatal("duplicate or missing charge")
	}
}
