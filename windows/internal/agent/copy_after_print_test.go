package agent

import (
	"context"
	"testing"
	"testing/synctest"
)

func TestConfirmedOriginalSuppressesOnlyItsOwnCopyAcrossLostAckAndRestart(t *testing.T) {
	for _, fault := range []string{"lost", "acked", "other_document", "other_fn", "gone"} {
		t.Run(fault, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				a, saleA, j := sampleAccess(), sale(t), Journal{t.TempDir()}
				d := newLiveRegister(t, &saleA, j, "sell", "automatic")
				turns := []exchangeTurn{{issue: &saleA}, {receive: func(r Reply) {
					if r.ID != saleA.ID || r.isPrintNotice() {
						t.Fatal("wrong original")
					}
				}}, {advance: func() {
					d.printed = fault != "gone"
					d.state.Paper, d.state.Ready = true, true
					d.state.Receipt, d.state.Document = 0, 0
				}}}
				if fault != "gone" {
					turns = append(turns, exchangeTurn{receive: func(r Reply) {
						if r.ID != saleA.ID || !r.isPrintNotice() {
							t.Fatal("missing print observation")
						}
					}, lost: fault == "lost"})
				} else {
					turns = append(turns, exchangeTurn{})
				}
				runSession(t, a, j, d.pipe(t, j), turns...)
				copy := numberedCopy(t, 10, 11)
				copy.ID, copy.Request.UUID = a.Public, a.Public
				fd := float64(10)
				if fault == "other_document" {
					fd++
				}
				if fault == "other_fn" {
					copy.Guard.FN = "9999999999999999"
				}
				copy.Request.Tasks = []object{{"type": "printFnDocument", "fiscalDocumentNumber": fd}}
				calls := 0
				print := func(context.Context, string, Command) Reply {
					calls++
					return unknown(copy.ID)
				}
				for _, c := range []Command{copy, copy, resultOf(copy)} {
					r := (Journal{j.Dir}).execute(t.Context(), a, c, print)
					if r.Data != nil || r.ID != copy.ID {
						t.Fatal("unsent or lost copy cannot become a confirmed print")
					}
				}
				blocked := fault == "lost" || fault == "acked"
				if (calls == 0) != blocked || calls > 1 || d.sale.writes != 1 {
					t.Fatalf("unexpected copy calls %d, fiscal calls %d", calls, d.sale.writes)
				}
			})
		})
	}
}

func TestLostStateAndPrintBatchKeepsBothDeliveries(t *testing.T) {
	notice := Reply{ID: sampleAccess().ID, Data: object{"service_original_printed": true}}
	state := Reply{ID: sampleAccess().Public, Data: object{"queueStatus": object{"isBlocked": false}}}
	for _, status := range []int{0, 409, 422, 503} {
		q := deliveries{waiting: []Reply{notice}}
		j := Journal{t.TempDir()}
		pair := q.withPrintNotice([]Reply{state})
		if len(pair) != 2 || pair[1].ID != notice.ID {
			t.Fatal("late print separated from state")
		}
		retry := q.withPrintNotice(q.next(j, sampleAccess(), pair, pair, status))
		if len(retry) != 1 || retry[0].ID != state.ID || len(q.waiting) != 1 {
			t.Fatal("a refused notice must not hold an independent state read")
		}
		left := q.next(j, sampleAccess(), retry, nil, 200)
		if len(left) != 1 || left[0].ID != notice.ID {
			t.Fatal("lost notice was acknowledged")
		}
	}
}
