package agent

import (
	"context"
	"os"
	"path/filepath"
	"testing"
	"testing/synctest"
	"time"
)

// Lose the child reply before .answer. A closed FD and an interrupted
// pre-FD report are indistinguishable from that missing reply alone.
func TestRunReportLosesUSBAcrossRestart(t *testing.T) {
	for _, kind := range []string{"openShift", "closeShift"} {
		for _, failure := range []string{"before_fd", "after_fd"} {
			t.Run(kind+"/"+failure, func(t *testing.T) {
				synctest.Test(t, func(t *testing.T) {
					a, j, c, b := sampleAccess(), Journal{t.TempDir()}, sale(t), sale(t)
					c.Request.Tasks = []object{{"type": kind}}
					b.ID, b.Request.UUID = a.ID, a.ID
					d := reportAtPaperOut(c, j, kind, failure)
					*c.Guard.FD, *c.Guard.Shift = d.last, d.number
					initial := d.last
					link := &reportUSB{interruptedReport: d, online: true}
					invoke := link.dropReply(t, j, c.ID)
					missing := func(r Reply) {
						if fingerprint(r) != fingerprint(unknown(c.ID)) {
							t.Fatal("inferred report or paper success")
						}
					}
					runSession(t, a, j, invoke, exchangeTurn{issue: &c}, exchangeTurn{receive: missing, lost: true}, exchangeTurn{receive: missing})
					wantFDs := 0
					if failure == "after_fd" {
						wantFDs = 1
					}
					if d.reportFDs != wantFDs || d.last-initial != wantFDs {
						t.Fatal("wrong number of initial FDs")
					}
					state := Command{ID: a.Public, Device: a.Device, Action: "state", Expires: c.Expires}
					query := resultOf(c)
					j = Journal{j.Dir}
					runSession(t, a, j, invoke, exchangeTurn{issue: &query}, exchangeTurn{receive: missing, issue: &c},
						exchangeTurn{receive: missing, issue: &state}, exchangeTurn{receive: func(r Reply) {
							if r.Error != "unavailable" || r.Data != nil {
								t.Fatal("offline state treated as free")
							}
						}})
					link.online = true
					d.state.Paper, d.state.Ready = true, true
					runSession(t, a, j, invoke, exchangeTurn{issue: &state}, exchangeTurn{receive: func(r Reply) {
						if d.state.Receipt != 0 || d.state.Document == 0 || r.Data["queueStatus"].(object)["isBlocked"] != true {
							t.Fatal("active report with zero receipt type treated as free")
						}
					}}, exchangeTurn{})
					// Only the peer supplies release and, if necessary, an open shift for B.
					d.releaseForIndependentSale()
					*b.Guard.FD, *b.Guard.Shift = d.last, d.number
					// Even after release, loss of paper alone must block the
					// final device preflight without calling registration.
					d.state.Paper, d.state.Ready = false, false
					if v, reason := readDevice(link, a.Serial, b.Device, true); reason != "" || b.matches(v, a.Serial) || d.writes != 0 {
						t.Fatal("document disappearance authorized a write without paper")
					}
					d.state.Paper, d.state.Ready = true, true
					runSession(t, a, j, invoke, exchangeTurn{issue: &query}, exchangeTurn{receive: missing, issue: &b},
						exchangeTurn{receive: func(r Reply) {
							if r.Data["uuid"] != b.ID {
								t.Fatal("independent receipt missing")
							}
						}, issue: &query}, exchangeTurn{receive: missing})
					if d.reportCalls != 1 || d.reportFDs != wantFDs || d.calls != 0 || d.writes != 1 || d.last != *b.Guard.FD+1 {
						t.Fatalf("report calls=%d FDs=%d continues=%d B=%d", d.reportCalls, d.reportFDs, d.calls, d.writes)
					}
					for _, ext := range []string{".answer", ".recovered", ".paper", ".continue"} {
						if _, err := os.Lstat(filepath.Join(j.Dir, c.ID+ext)); !os.IsNotExist(err) {
							t.Fatalf("unexpected report record %s", ext)
						}
					}
				})
			})
		}
	}
}

type reportUSB struct {
	*interruptedReport
	online bool
}

func (d *reportUSB) call(task object, deadline *time.Time) (object, int) {
	if !d.online {
		return nil, -1
	}
	r, code := d.interruptedReport.call(task, deadline)
	if task["type"] == "getDeviceStatus" {
		r["deviceStatus"].(object)["paperPresent"] = d.reportCalls == 0 || d.state.Paper
	}
	return r, code
}

func (d *reportUSB) dropReply(t *testing.T, j Journal, id string) DeviceCall {
	t.Helper()
	return func(ctx context.Context, s string, cmd Command) Reply {
		if cmd.Action == "paper" || cmd.Action == "recover" {
			t.Fatal("no receipt proof for a report")
		}
		if !d.online && cmd.Action != "state" {
			t.Fatal("unexpected device call while offline")
		}
		r := j.runJob(ctx, work{s, cmd, cmd.check}, d)
		if cmd.ID != id {
			return r
		}
		if cmd.Action != "submit" || d.reportCalls != 1 {
			t.Fatal("report called twice")
		}
		d.online = false
		return unknown(cmd.ID)
	}
}
