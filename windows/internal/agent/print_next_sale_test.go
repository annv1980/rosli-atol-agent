package agent

import (
	"context"
	"testing"
	"testing/synctest"
)

// An independently queued sale can consume every successful poll. The
// active child's last opportunity to check A is the state read before B.
func TestAutonomousPrintWithNoIdlePollBeforeNextSale(t *testing.T) {
	for _, kind := range []string{"sell", "sellReturn", "openShift", "closeShift"} {
		for _, result := range []string{"printed", "gone", "new_fd", "reappeared"} {
			t.Run(kind+"/"+result, func(t *testing.T) {
				synctest.Test(t, func(t *testing.T) {
					c, a, j, b := sale(t), sampleAccess(), Journal{t.TempDir()}, sale(t)
					d := newLiveRegister(t, &c, j, kind, "automatic")
					pipe := d.pipe(t, j)
					var earlier printerState
					invoke := func(ctx context.Context, serial string, cmd Command) Reply {
						r := pipe(ctx, serial, cmd)
						if result == "reappeared" && cmd.Action == "state" && earlier.Document != 0 {
							d.state = earlier
							d.printed = false
							earlier = printerState{}
						}
						return r
					}
					inv := Command{ID: a.Public, Action: "inventory", Device: a.Device, Expires: c.Expires}
					state := Command{ID: a.ID, Action: "state", Device: a.Device, Expires: c.Expires}
					b.ID = "00000000-0000-4000-8000-000000000082"
					b.Request.UUID = b.ID
					replace := func() {
						earlier = d.state
						earlier.Paper, earlier.Ready = true, true
						d.printed = result != "gone"
						d.state.Paper, d.state.Ready, d.state.Document, d.state.Receipt = true, true, 0, 0
						if d.report != nil {
							if kind == "closeShift" {
								d.report.shift = "closed"
							} else {
								d.report.shift = "opened"
							}
							if result == "new_fd" {
								d.report.last++
								d.p.FD++
							}
						} else if result == "new_fd" {
							d.p.FD++
							d.sale.last++
						}
					}
					proceed := func() {
						if result == "reappeared" {
							d.state.Document, d.state.Receipt = 0, 0
						}
						if d.report != nil {
							if kind == "closeShift" {
								d.report.releaseForIndependentSale()
							}
							*b.Guard.FD, *b.Guard.Shift = d.report.last, d.report.number
						} else {
							*b.Guard.FD = d.sale.last
						}
					}
					turns := []exchangeTurn{
						{issue: &c},
						{receive: func(r Reply) {
							if r.ID != c.ID || r.isPrintNotice() || r.Data["uuid"] != c.ID {
								t.Fatal("missing initial result")
							}
						}, advance: replace, issue: &inv},
						{receive: func(r Reply) {
							if r.ID != inv.ID || r.Error != "" {
								t.Fatal("missing inventory")
							}
						}, issue: &state},
					}
					idle := func(r Reply) {
						if r.ID != state.ID || r.Data["queueStatus"].(object)["isBlocked"] != false {
							t.Fatal("device not released")
						}
					}
					// The next sale requires an independently opened shift after closing.
					if kind == "closeShift" {
						turns = append(turns, exchangeTurn{receive: idle, advance: proceed, issue: &state})
					}
					turns = append(turns, exchangeTurn{receive: idle, advance: func() {
						if kind != "closeShift" {
							proceed()
						}
					}, issue: &b}, exchangeTurn{receive: func(r Reply) {
						if r.ID != b.ID || r.Data["uuid"] != b.ID || r.isPrintNotice() {
							t.Fatal("the following sale should pass")
						}
					}})
					if result == "printed" {
						turns[3].notice = func(r Reply) {
							if !r.isPrintNotice() || r.ID != c.ID || r.Data["uuid"] != c.ID {
								t.Fatal("wrong confirmation")
							}
						}
					}
					runSession(t, a, j, invoke, append(turns, exchangeTurn{})...)
					if d.calls != 0 || d.sale != nil && d.sale.writes != 2 || d.report != nil && (d.report.reportFDs != 1 || d.report.reportCalls != 1 || d.report.writes != 1) {
						t.Fatal("extra continuation or registration")
					}
				})
			})
		}
	}
}
