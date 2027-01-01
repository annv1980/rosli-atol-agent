package agent

import (
	"context"
	"testing"
	"testing/synctest"
	"time"
)

// This is the existing training task. It has neither positions nor a trusted
// per-task record in the USB driver's electronic journal.
func trainingCorrection(t *testing.T) Command {
	t.Helper()
	var b Command
	if err := decode([]byte(`{"id":"51515151-2222-4222-9222-555555555555","action":"submit","device_id":"rosli",
 "expires_at":"2099-01-01T10:00:00Z",
 "request":{"uuid":"51515151-2222-4222-9222-555555555555","request":[{"type":"sellCorrection","correctionType":"self","correctionBaseDate":"2026.12.22","taxationType":"usnIncome","operator":{"name":"training"},"payments":[{"type":"cash","sum":12.5}],"taxes":[{"type":"none","sum":12.5}]}]},
 "correction_guard":{"serial":"000123","fn":"1111111111111111","shift":3,"last_fd":9},
 "service_guard":{"fn_number":"1111111111111111","registration_number":"2222222222222222","shift_number":3,"last_check_number":9}}`), &b); err != nil {
		t.Fatal(err)
	}
	return b
}

type correctionDevice struct {
	successiveSales
	corrections int
	recorded    bool
}

func (d *correctionDevice) call(task object, deadline *time.Time) (object, int) {
	if task["type"] != "sellCorrection" {
		return d.successiveSales.call(task, deadline)
	}
	d.corrections++
	if !d.recorded {
		return nil, -1
	}
	d.last++
	return object{"fiscalParams": object{
		"fiscalDocumentNumber": float64(d.last), "fnNumber": "1111111111111111", "registrationNumber": "2222222222222222",
		"shiftNumber": float64(3), "fiscalDocumentSign": "123456", "fiscalDocumentDateTime": "2026-12-27T15:11:00+03:00", "total": 12.5,
	}}, 0
}

func TestRunCorrectionLooksUpOnlyItsOwnUUIDAfterRestart(t *testing.T) {
	for _, mode := range []string{"saved", "lost_after_fd", "lost_before_fd"} {
		t.Run(mode, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				a, j := sampleAccess(), Journal{t.TempDir()}
				original, b, next := sale(t), trainingCorrection(t), sale(t)
				next.ID, next.Request.UUID = a.ID, a.ID
				d := &correctionDevice{successiveSales: successiveSales{last: 9}, recorded: mode != "lost_before_fd"}
				calls := 0
				invoke := func(_ context.Context, s string, c Command) Reply {
					calls++
					if c.Action != "submit" || c.ID != b.ID && c.ID != next.ID {
						t.Fatal("unexpected device call")
					}
					r := perform(d, s, c)
					if c.ID == b.ID && mode != "saved" {
						return unknown(c.ID)
					}
					return r
				}
				check := func(r Reply) { checkCorrectionAnswer(t, b.ID, mode == "saved", r) }
				runSession(t, a, j, invoke, exchangeTurn{issue: &b}, exchangeTurn{receive: check, lost: true}, exchangeTurn{receive: check})
				*next.Guard.FD = d.last
				lookup, foreign := resultOf(b), resultOf(original)
				runSession(t, a, Journal{j.Dir}, invoke, exchangeTurn{issue: &next}, exchangeTurn{receive: func(r Reply) {
					if r.Data["uuid"] != next.ID {
						t.Fatal("independent receipt blocked")
					}
				}, issue: &foreign}, exchangeTurn{receive: func(r Reply) {
					if fingerprint(r) != fingerprint(unknown(original.ID)) {
						t.Fatal("returned B for A")
					}
				}, issue: &lookup}, exchangeTurn{receive: check, issue: &b}, exchangeTurn{receive: check})
				expected := 10
				if d.recorded {
					expected++
				}
				if calls != 2 || d.corrections != 1 || d.writes != 1 || d.last != expected {
					t.Fatalf("calls=%d corrections=%d sales=%d last=%d", calls, d.corrections, d.writes, d.last)
				}
			})
		})
	}
}

func checkCorrectionAnswer(t *testing.T, id string, saved bool, r Reply) {
	t.Helper()
	if !saved {
		if fingerprint(r) != fingerprint(unknown(id)) {
			t.Fatal("missing proof was accepted")
		}
		return
	}
	if r.ID != id || r.Data["uuid"] != id || r.Error != "" {
		t.Fatal("lost saved correction")
	}
	tasks, _ := r.Data["results"].([]any)
	if len(tasks) != 1 {
		t.Fatal("expected a single result")
	}
	task, _ := tasks[0].(object)
	result, _ := task["result"].(object)
	p, _ := result["fiscalParams"].(object)
	if task["status"] != "ready" || p["fiscalDocumentNumber"] != float64(10) || p["total"] != 12.5 || p["fiscalDocumentSign"] != "123456" {
		t.Fatal("returned a different FD")
	}
}

// Formatting a 1.2 request in Integrations does not grant a USB write.
// Reusing a prior correction UUID with a changed request is also forbidden.
func TestCorrectionGuardCannotAuthorizeItemsOrAChangedReplay(t *testing.T) {
	a, j := sampleAccess(), Journal{t.TempDir()}
	b := trainingCorrection(t)
	doc := b.Request.Tasks[0]
	delete(doc, "taxes")
	doc["items"] = []any{object{"type": "position", "name": "training", "quantity": 1.25, "price": 10.0, "amount": 12.5, "tax": object{"type": "vat5"}, "paymentMethod": "fullPayment", "paymentObject": "service"}}
	doc["total"] = 12.5
	if r := j.execute(t.Context(), a, b, noDevice(t)); fingerprint(r) != fingerprint(invalid(b.ID)) {
		t.Fatal("unauthorized correction with positions")
	}
	b = trainingCorrection(t)
	d := &correctionDevice{successiveSales: successiveSales{last: 9}, recorded: true}
	r := j.execute(t.Context(), a, b, func(_ context.Context, s string, c Command) Reply { return perform(d, s, c) })
	if r.Data["uuid"] != b.ID || d.corrections != 1 {
		t.Fatal("training fixture")
	}
	b.Request.Tasks[0]["correctionBaseDate"] = "2026.12.21"
	if r := j.execute(t.Context(), a, b, noDevice(t)); fingerprint(r) != fingerprint(invalid(b.ID)) {
		t.Fatal("returned a saved result for a different correction basis")
	}
	if r := j.execute(t.Context(), a, resultOf(b), noDevice(t)); r.Data["uuid"] != b.ID {
		t.Fatal("original answer lost")
	}
}

func TestOrdinaryServiceRejectsModelProofEvenOnOtherwiseValidCommands(t *testing.T) {
	for _, cmd := range []Command{sale(t), trainingCorrection(t), directCorrection(t), resultOf(sale(t))} {
		cmd.Model = &correctionTrial{ID: cmd.ID}
		a := sampleAccess()
		if cmd.validate(a) || cmd.validDocument(a.Serial) {
			t.Fatal("a model proof cannot enable the physical path")
		}
		invoke := func(context.Context, string, Command) Reply {
			t.Fatal("model input reached a normal device")
			return Reply{}
		}
		if r := (Journal{t.TempDir()}).execute(t.Context(), a, cmd, invoke); r.Error != "invalid_response" {
			t.Fatal("model input passed a normal journal")
		}
	}
}
