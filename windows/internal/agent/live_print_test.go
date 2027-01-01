package agent

import (
	"context"
	"io"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"testing"
	"testing/synctest"
	"time"
)

// A fresh driver does not inherit the original document's closing counters.
type liveRegister struct {
	*paperModel
	sale                  *interruptedSale
	report                *interruptedReport
	printed, disconnected bool
	fault                 string
}

func (d *liveRegister) call(q object, deadline *time.Time) (object, int) {
	if d.sale != nil {
		return d.sale.call(q, deadline)
	}
	if q["type"] == "getFnDocument" {
		if q["fiscalDocumentNumber"] != d.p.FD || q["withRawData"] != false || deadline != nil {
			return nil, -1
		}
		return object{"documentTLV": d.fn}, 0
	}
	res, code := d.report.call(q, deadline)
	if q["type"] == d.report.kind && code == 0 {
		d.p.Shift, d.p.FD = d.report.number, d.report.last
		d.fn["1040"], d.fn["1038"] = float64(d.p.FD), float64(d.p.Shift)
		d.fn["fiscalDocumentType"], d.fn["short"] = d.report.kind, false
	}
	return res, code
}
func (d *liveRegister) documentPrint() (bool, bool) { return d.printed, !d.disconnected }
func (d *liveRegister) receiptClosed() bool         { return d.state.Document == 0 && d.state.Receipt == 0 }
func (d *liveRegister) continuePrint() bool {
	if d.fault == "delayed" {
		d.reason = "still_active"
	}
	ok := d.paperModel.continuePrint()
	d.printed = d.fault != "empty" && d.fault != "no_proof" && d.fault != "delayed"
	if d.fault == "usb_after" {
		d.disconnected = true
	}
	return ok && d.fault != "lost"
}

// Same local frames and same single ownership as the USB child. Only the
// register and the OS-level stream endpoints are supplied by this test.
func (d *liveRegister) pipe(t *testing.T, j Journal) DeviceCall {
	return testDriverPipe(t, j, func() printingDevice { return d })
}

func testDriverPipe(t *testing.T, j Journal, open func() printingDevice) DeviceCall {
	return func(ctx context.Context, serial string, c Command) Reply {
		slot := ctx.Value(childSlotKey{}).(*childSlot)
		job := work{serial, c, c.check}
		if r, ok := slot.resume(job); ok {
			return r
		}
		slot.release()
		d := open()
		parent, child := net.Pipe()
		done := make(chan struct{})
		go func() {
			defer close(done)
			defer child.Close()
			scanner := usbReader(child)
			first, ok := readWork(scanner)
			if ok {
				j.serveDriver(ctx, first, d, scanner, child)
			}
		}()
		timer := slot.watchdog(func() { _ = parent.Close() })
		slot.attach(c.ID, parent, parent, func() error {
			defer timer.Stop()
			<-done
			return nil
		})
		return slot.send(job)
	}
}

func newLiveRegister(t *testing.T, c *Command, j Journal, kind, fault string) *liveRegister {
	d := &liveRegister{fault: fault}
	if kind == "openShift" || kind == "closeShift" {
		c.Request.Tasks = []object{{"type": kind}}
		d.report = reportAtPaperOut(*c, j, kind, fault)
		d.paperModel = d.report.paperModel
		*c.Guard.FD, *c.Guard.Shift = d.report.last, d.report.number
	} else {
		c.Request.Tasks[0]["type"] = kind
		d.paperModel = &paperModel{evidenceDevice: specimen(c.ID, kind == "sellReturn"), path: filepath.Join(j.Dir, c.ID)}
		d.sale = &interruptedSale{successiveSales: successiveSales{last: 9}, paperModel: d.paperModel}
	}
	return d
}

func TestOriginalPrinterThroughChildPipe(t *testing.T) {
	for _, kind := range []string{"openShift", "closeShift", "sell", "sellReturn"} {
		for _, fault := range []string{"replace", "automatic", "gone", "new_fd", "different", "empty", "lost", "no_proof", "usb_after", "usb_before", "lost_ack", "delayed", "restart", "reserved", "before_fd"} {
			if fault == "before_fd" && kind != "openShift" && kind != "closeShift" {
				continue
			}
			t.Run(kind+"/"+fault, func(t *testing.T) {
				synctest.Test(t, func(t *testing.T) {
					c, a, j := sale(t), sampleAccess(), Journal{t.TempDir()}
					d := newLiveRegister(t, &c, j, kind, fault)
					invoke := d.pipe(t, j)
					received := func(r Reply) {
						if r.ID != c.ID || r.Data["uuid"] != c.ID || r.Data["service_original_printed"] != nil {
							t.Fatal("not the initial fiscal answer")
						}
					}
					completed := func(r Reply) {
						if r.ID != c.ID || r.Data["uuid"] != c.ID || r.Data["service_original_printed"] != true {
							t.Fatal("missing original print confirmation")
						}
					}
					replace := func() {
						d.state.Paper, d.state.Ready = true, true
						switch fault {
						case "automatic", "gone":
							d.printed = fault == "automatic"
							d.state.Receipt, d.state.Document = 0, 0
						case "new_fd":
							d.p.FD++
						case "different":
							d.state.Document = 99
						case "usb_before":
							d.disconnected = true
						case "reserved":
							if persist(d.path+".continue", []byte("no second attempt")) != nil {
								t.Fatal("reservation")
							}
						}
					}
					initial := exchangeTurn{issue: &c}
					outcome := exchangeTurn{receive: received}
					turns := []exchangeTurn{initial, outcome, {advance: replace}}
					if fault == "usb_before" {
						turns = append(turns, exchangeTurn{advance: func() { d.disconnected = false }})
					}
					if fault == "delayed" {
						turns = append(turns, exchangeTurn{}, exchangeTurn{advance: func() {
							if d.calls != 1 {
								t.Fatal("missing or repeated continuation")
							}
							d.state.Receipt, d.state.Document, d.printed = 0, 0, true
						}})
					}
					want := 0
					switch fault {
					case "replace", "automatic", "lost", "usb_before", "lost_ack", "delayed":
						if fault != "automatic" {
							want = 1
						}
						turns = append(turns, exchangeTurn{receive: completed, lost: fault == "lost_ack"})
					case "restart":
						turns = []exchangeTurn{initial, outcome}
					default:
						if fault == "empty" || fault == "no_proof" || fault == "usb_after" {
							want = 1
						}
						turns = append(turns, exchangeTurn{}, exchangeTurn{})
					}
					runSession(t, a, j, invoke, turns...)
					if fault == "lost_ack" {
						runSession(t, a, j, invoke, exchangeTurn{}, exchangeTurn{receive: completed})
						if len(j.pendingDeliveries(a).waiting) != 0 {
							t.Fatal("duplicate completion after ACK")
						}
					}
					if fault == "restart" {
						replace()
						runSession(t, a, j, invoke, exchangeTurn{}, exchangeTurn{}, exchangeTurn{})
						if d.sale != nil {
							want = 1
						} else {
							// The driver lost its counters. The device completes autonomously.
							d.state.Document, d.printed = 0, true
							runSession(t, a, j, invoke, exchangeTurn{}, exchangeTurn{})
							if raw, err := os.ReadFile(d.path + ".paper.end"); err != nil || len(raw) != 0 {
								t.Fatal("retained or confirmed report after loss of driver")
							}
						}
					}
					lookup := resultOf(c)
					runSession(t, a, j, invoke, exchangeTurn{issue: &lookup}, exchangeTurn{receive: received})
					if d.calls != want || d.report != nil && d.report.reportCalls != 1 || d.sale != nil && d.sale.writes != 1 {
						t.Fatalf("continued %d times, expected %d; operation must run once", d.calls, want)
					}
					if fault == "before_fd" && d.report.reportFDs != 0 {
						t.Fatal("registered a second report")
					}
					if fault != "before_fd" && d.report != nil && d.report.reportFDs != 1 {
						t.Fatal("wrong number of reports")
					}
					if fault == "new_fd" {
						if raw, err := os.ReadFile(d.path + ".paper.end"); err != nil || len(raw) != 0 {
							t.Fatal("superseded document kept the live driver")
						}
					}
					if fault == "gone" || fault == "empty" || fault == "restart" || fault == "usb_after" || fault == "no_proof" {
						if raw, _ := os.ReadFile(d.path + ".paper.end"); len(raw) != 0 {
							t.Fatal("no direct print proof")
						}
					}
				})
			})
		}
	}
}

func TestLostPrintNoticeSurvivesReadingTheFiscalResult(t *testing.T) {
	for _, kind := range []string{"openShift", "closeShift", "sell", "sellReturn"} {
		t.Run(kind, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				c, a, j := sale(t), sampleAccess(), Journal{t.TempDir()}
				d := newLiveRegister(t, &c, j, kind, "replace")
				invoke := d.pipe(t, j)
				notice := func(r Reply) {
					if !r.isPrintNotice() || r.ID != c.ID {
						t.Fatal("wrong notice")
					}
				}
				original := func(r Reply) {
					if r.isPrintNotice() || r.Data["uuid"] != c.ID {
						t.Fatal("wrong fiscal answer")
					}
				}
				runSession(t, a, j, invoke, exchangeTurn{issue: &c}, exchangeTurn{receive: original},
					exchangeTurn{advance: func() { d.state.Paper, d.state.Ready = true, true }},
					exchangeTurn{receive: notice, lost: true})
				q := j.pendingDeliveries(a)
				if len(q.waiting) != 1 {
					t.Fatal("notice disappeared")
				}
				pending := q.next(j, a, q.waiting, q.waiting, http.StatusConflict)
				if len(pending) != 0 || len(q.waiting) != 1 {
					t.Fatal("rejection acknowledged or blocked the next poll")
				}
				result := resultOf(c)
				runSession(t, a, j, invoke, exchangeTurn{issue: &result}, exchangeTurn{receive: original}, exchangeTurn{receive: notice})
				if d.calls != 1 || len(j.pendingDeliveries(a).waiting) != 0 {
					t.Fatal("continued again or duplicate notice after ACK")
				}
			})
		})
	}
}

func TestUncleanChildExitNeverReplaysTheRequest(t *testing.T) {
	for _, action := range []string{"state", "inventory", "paper", "submit"} {
		c := sale(t)
		c.Action = action
		if action != "submit" {
			c.Request = nil
		}
		s := &childSlot{id: c.ID, close: func() error { return io.ErrUnexpectedEOF }, exchange: func(work) (childReply, bool) {
			return childReply{Reply: Reply{ID: c.ID, Data: object{"uuid": c.ID}}}, true
		}}
		job := work{Command: c}
		if action == "submit" {
			if fingerprint(s.send(job)) != fingerprint(unknown(c.ID)) {
				t.Fatal("trusted crashed child")
			}
			continue
		}
		if r, handled := s.resume(job); handled != (action == "paper") || r.Error != "unavailable" || s.exchange != nil {
			t.Fatal("only a pure state read may retry with a fresh process")
		}
	}
}
