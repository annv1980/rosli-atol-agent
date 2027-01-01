package agent

import (
	"context"
	"os"
	"path/filepath"
	"testing"
	"testing/synctest"
)

func TestRunPaperWatchSurvivesUnavailableChildBeforeAttempt(t *testing.T) {
	for _, kind := range []string{"sell", "sellReturn"} {
		for _, reason := range []string{"before", "repeated", "after", "autonomous", "foreign", "reserved", "active_report"} {
			t.Run(kind+"/"+reason, func(t *testing.T) {
				synctest.Test(t, func(t *testing.T) {
					a, j := sampleAccess(), Journal{t.TempDir()}
					first, next := sale(t), sale(t)
					first.Request.Tasks[0]["type"] = kind
					next.ID, next.Request.UUID = a.ID, a.ID
					path := filepath.Join(j.Dir, first.ID)
					d := &interruptedSale{successiveSales: successiveSales{last: 9}, paperModel: &paperModel{evidenceDevice: specimen(first.ID, kind == "sellReturn"), path: path}}
					child := d.child(t, j)
					jobs := 0
					invoke := func(ctx context.Context, s string, c Command) Reply {
						if c.Action != "paper" {
							return child(ctx, s, c)
						}
						jobs++
						if jobs == 1 || reason == "repeated" && jobs == 2 {
							if c.ID != first.ID || c.Request != nil {
								t.Fatal("paper watch for another operation")
							}
							switch reason {
							case "reserved":
								if persist(path+".continue", nil) != nil {
									t.Fatal("reservation fixture")
								}
							case "after":
								child(ctx, s, c)
								if d.calls != 1 {
									t.Fatal("no attempt before lost reply")
								}
							case "foreign":
								d.foreignEcho(t, next.ID)
							case "autonomous":
								d.state.Receipt, d.state.Document = 0, 0
							case "active_report":
								d.state.Receipt, d.state.Document = 0, 6
							}
							return Reply{ID: c.ID, Error: "unavailable"}
						}
						return child(ctx, s, c)
					}
					var original string
					save := func(r Reply) {
						if r.Data["uuid"] != first.ID || r.Data["results"].([]any)[0].(object)["result"].(object)["warnings"].(object)["notPrinted"] != true {
							t.Fatal("invalid original print warning")
						}
						if original != "" && fingerprint(r) != original {
							t.Fatal("changed original reply")
						}
						original = fingerprint(r)
					}
					runSession(t, a, j, invoke, exchangeTurn{issue: &first}, exchangeTurn{receive: save, lost: true}, exchangeTurn{receive: save, advance: func() {
						d.state.Paper = true
						d.state.Ready = true
					}}, exchangeTurn{}, exchangeTurn{}, exchangeTurn{})
					want := 0
					if reason == "before" || reason == "repeated" || reason == "after" {
						want = 1
					}
					if d.calls != want || d.writes != 1 || d.last != 10 || d.calls != 0 && d.postReads == 0 {
						t.Fatalf("before restart: observations=%d attempts=%d submissions=%d head=%d", jobs, d.calls, d.writes, d.last)
					}
					if reason == "reserved" && jobs != 1 {
						t.Fatal("retried a reserved observation")
					}
					if _, err := os.Stat(path + ".continue"); (err == nil) != (want == 1 || reason == "reserved") {
						t.Fatal("reservation mismatch")
					}
					// An external release in negative cases only lets B proceed. It is not
					// evidence that A was printed or that the user received it.
					d.state = printerState{Paper: true, Ready: true}
					*next.Guard.FD = d.last
					query := resultOf(first)
					runSession(t, a, Journal{j.Dir}, invoke, exchangeTurn{issue: &query}, exchangeTurn{receive: save}, exchangeTurn{issue: &next}, exchangeTurn{receive: func(r Reply) {
						if r.Data["uuid"] != next.ID {
							t.Fatal("independent receipt blocked")
						}
					}})
					if d.writes != 2 || d.last != 11 || d.calls != want {
						t.Fatal("duplicate or missing operation")
					}
				})
			})
		}
	}
}
