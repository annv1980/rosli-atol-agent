package agent

import (
	"testing"
	"testing/synctest"
)

func TestExchangeObservesOriginalWithoutAddingAResult(t *testing.T) {
	for _, path := range []string{"auto", "delayed", "reserved", "replaced", "idle", "disconnected"} {
		t.Run(path, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				c, a, j := sale(t), sampleAccess(), Journal{t.TempDir()}
				d := newLiveRegister(t, &c, j, "sell", path)
				sample := func(stage string) func(*printProgress) {
					return func(p *printProgress) {
						if stage == "" && p == nil {
							return
						}
						if p == nil || *p != (printProgress{c.ID, d.p.FD, stage}) {
							t.Fatalf("wanted stage %q, got %+v", stage, p)
						}
					}
				}
				turns := []exchangeTurn{
					{issue: &c, sample: sample("")},
					{sample: sample("paper_out"), receive: func(r Reply) {
						if r.ID != c.ID || r.isPrintNotice() {
							t.Fatal("expected original receipt")
						}
					}},
					{sample: sample("paper_out"), advance: func() {
						d.state.Paper = true
						d.reason = "missing_sensor" // paper seen, printer not yet ready
					}},
					{sample: sample("checking"), advance: func() {
						d.state.Ready, d.reason = true, ""
						switch path {
						case "auto", "idle":
							d.state.Receipt, d.state.Document, d.printed = 0, 0, path == "auto"
						case "reserved":
							if persist(d.path+".continue", []byte("reserved")) != nil {
								t.Fatal("reservation")
							}
						case "replaced":
							d.state.ReceiptCounter++
						case "disconnected":
							d.disconnected = true
						}
					}},
				}
				want := 0
				if path == "delayed" {
					want = 1
					turns = append(turns, exchangeTurn{sample: sample("continuing")},
						exchangeTurn{sample: sample("continuing"), advance: func() {
							d.state.Receipt, d.state.Document, d.printed = 0, 0, true
						}})
				}
				final := exchangeTurn{sample: sample("")}
				if path == "auto" || path == "delayed" {
					final.receive = func(r Reply) {
						if !r.isPrintNotice() || r.ID != c.ID {
							t.Fatal("missing confirmation")
						}
					}
				}
				runSession(t, a, j, d.pipe(t, j), append(turns, final)...)
				if d.calls != want || d.sale.writes != 1 {
					t.Fatalf("continued %d times, wrote %d", d.calls, d.sale.writes)
				}
			})
		})
	}
}
