package agent

import (
	"context"
	"os"
	"path/filepath"
	"testing"
	"testing/synctest"
)

// ATOL documents a successful ContinuePrint even if no document remains.
// Only the test peer knows whether it actually had something to continue.
type completionRegister struct {
	*interruptedSale
	nothingPending bool
	continued      int
}

func (d *completionRegister) continuePrint() bool {
	if d.nothingPending {
		// The document disappeared between the last check and the command.
		// Its physical outcome is unknown.
		d.state.Receipt, d.state.Document = 0, 0
	} else {
		d.continued++
	}
	return d.paperModel.continuePrint()
}

func TestRunPrintCompletionCannotBeInferredFromAnIdleDevice(t *testing.T) {
	for _, kind := range []string{"sell", "sellReturn"} {
		t.Run(kind, func(t *testing.T) {
			continued := completionTrace(t, kind, false)
			noPending := completionTrace(t, kind, true)
			if continued == "" || continued != noPending {
				t.Fatal("review new observable evidence from the driver, journal or exchange")
			}
		})
	}
}

func completionTrace(t *testing.T, kind string, empty bool) string {
	t.Helper()
	var trace string
	synctest.Test(t, func(t *testing.T) {
		a, j, c, b := sampleAccess(), Journal{t.TempDir()}, sale(t), sale(t)
		c.Request.Tasks[0]["type"] = kind
		b.ID, b.Request.UUID = a.ID, a.ID
		path := filepath.Join(j.Dir, c.ID)
		d := &completionRegister{interruptedSale: &interruptedSale{
			successiveSales: successiveSales{last: 9},
			paperModel:      &paperModel{evidenceDevice: specimen(c.ID, kind == "sellReturn"), path: path},
		}, nothingPending: empty}
		var replies []Reply
		invoke := func(ctx context.Context, s string, cmd Command) Reply {
			r := j.runJob(ctx, work{s, cmd, cmd.check}, d)
			if cmd.ID == c.ID {
				replies = append(replies, r)
			}
			return r
		}
		check := func(r Reply) {
			if r.Data["uuid"] != c.ID || r.Data["results"].([]any)[0].(object)["result"].(object)["warnings"].(object)["notPrinted"] != true {
				t.Fatal("original warning was replaced")
			}
			replies = append(replies, r)
		}
		runSession(t, a, j, invoke, exchangeTurn{issue: &c}, exchangeTurn{receive: check, lost: true}, exchangeTurn{receive: check}, exchangeTurn{})
		d.state.Paper, d.state.Ready = true, true
		runSession(t, a, Journal{j.Dir}, invoke, exchangeTurn{}, exchangeTurn{})
		want := 1
		if empty {
			want = 0
		}
		if d.calls != 1 || d.continued != want || d.postReads == 0 || !d.receiptClosed() {
			t.Fatal("the two different continuation outcomes must both end idle")
		}
		var records []string
		for _, ext := range []string{".intent", ".answer", ".paper", ".continue", ".paper.end"} {
			content, err := os.ReadFile(path + ext)
			if err != nil {
				t.Fatal(err)
			}
			records = append(records, fingerprint(content))
		}
		query := resultOf(c)
		*b.Guard.FD = d.last
		runSession(t, a, Journal{j.Dir}, invoke, exchangeTurn{issue: &query}, exchangeTurn{receive: check, issue: &b},
			exchangeTurn{receive: func(r Reply) {
				if r.Data["uuid"] != b.ID {
					t.Fatal("B missing")
				}
			}})
		if d.calls != 1 || d.writes != 2 || d.last != 11 {
			t.Fatal("repeated continuation or registration")
		}
		trace = fingerprint([]any{replies, records})
	})
	return trace
}

// A numbered SDK lookup skips checkDocumentClosed for an older FD. The
// direct service must keep its own conservative warning, including on disk.
func TestOlderFNResultCannotReplaceARecoveryWithNoPrintProof(t *testing.T) {
	raw, err := os.ReadFile("testdata/older_fn_results.json")
	var historical map[string]object
	if err != nil || decode(raw, &historical) != nil {
		t.Fatal("missing SDK projection")
	}
	a, j, c := sampleAccess(), Journal{t.TempDir()}, sale(t)
	stop := j.execute(t.Context(), a, c, func(context.Context, string, Command) Reply { return unknown(c.ID) })
	lookup := resultOf(c)
	for _, kind := range []string{"receipt", "open_shift", "close_shift"} {
		task, err := completedTask(historical[kind])
		if err != nil {
			t.Fatal(err)
		}
		r := j.recoverMissing(t.Context(), a, lookup, func(context.Context, string, Command) Reply {
			return Reply{ID: c.ID, Data: object{"uuid": c.ID, "results": []object{task}}}
		}, stop)
		if fingerprint(r) != fingerprint(stop) {
			t.Fatalf("accepted historical %s as a verified recovery", kind)
		}
	}
	e := specimen(c.ID, false)
	e.p.FD = 11
	e.documentDate = e.fn["1012"].(string)
	got := j.recoverMissing(t.Context(), a, lookup, func(_ context.Context, s string, cmd Command) Reply {
		return inspectReceipt(e, s, cmd, *cmd.check)
	}, stop)
	result := got.Data["results"].([]object)[0]["result"].(object)
	if result["fiscalParams"].(object)["fiscalDocumentNumber"] != 10 ||
		fingerprint(result["warnings"]) != fingerprint(object{"recovered": true, "notPrinted": true}) {
		t.Fatal("unconfirmed print")
	}
	replayed := (Journal{j.Dir}).recoverMissing(t.Context(), a, lookup, noDevice(t), stop)
	if fingerprint(replayed) != fingerprint(got) {
		t.Fatal("restart changed the paper warning")
	}
}
