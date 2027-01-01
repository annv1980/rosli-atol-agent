package agent

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

func sampleAccess() Access {
	return Access{
		ID: "12222222-2222-4222-9222-555555555555", Public: "22222222-2222-4222-9222-555555555555",
		Device: "rosli", Serial: "000123", Token: strings.Repeat("a", 64), Secret: strings.Repeat("b", 64),
	}
}
func sale(t *testing.T) Command {
	const fixture = `{"id":"41414141-2222-4222-9222-555555555555","action":"submit","device_id":"rosli",
 "expires_at":"2099-01-01T10:00:00Z",
 "request":{"uuid":"41414141-2222-4222-9222-555555555555","request":[{"type":"sell","taxationType":"usnIncome","items":[{"type":"position","name":"private_product"}],"total":12.5}]},
 "service_guard":{"fn_number":"1111111111111111","registration_number":"2222222222222222","shift_number":3,"last_check_number":9}}`
	var c Command
	if err := decode([]byte(fixture), &c); err != nil {
		t.Fatal(err)
	}
	return c
}

func TestJournalPrecedesDLLAndReplaysOnlySanitizedResult(t *testing.T) {
	a := sampleAccess()
	j := Journal{t.TempDir()}
	ctx := context.Background()
	var calls int
	invoke := func(_ context.Context, s string, c Command) Reply {
		calls++
		if _, err := os.Stat(filepath.Join(j.Dir, c.ID+".intent")); err != nil {
			t.Fatal("no durable intent")
		}
		return Reply{ID: c.ID, Data: object{"uuid": c.ID, "results": []object{{"status": "ready"}}}}
	}
	c := sale(t)
	first := j.execute(ctx, a, c, invoke)
	if first.Error != "" || first.Data == nil {
		t.Fatal("missing answer")
	}
	for _, attempt := range []Command{sale(t), {ID: c.ID, Device: c.Device, Action: "result"}} {
		r := (Journal{j.Dir}).execute(ctx, a, attempt, invoke)
		if r.Data["uuid"] != c.ID || calls != 1 {
			t.Fatal("replayed call")
		}
	}
	raw, err := os.ReadFile(filepath.Join(j.Dir, c.ID+".answer"))
	if err != nil || strings.Contains(string(raw), "private_product") || strings.Contains(string(raw), a.Token) {
		t.Fatal("unsafe answer")
	}
	if err := os.Remove(filepath.Join(j.Dir, c.ID+".intent")); err != nil {
		t.Fatal(err)
	}
	if j.execute(ctx, a, c, invoke).Error != "" || calls != 1 {
		t.Fatal("called DLL after partial restore")
	}
	other := a
	other.Public = a.ID
	if j.execute(ctx, other, c, invoke).Error == "" || calls != 1 {
		t.Fatal("reused a different binding")
	}
	if err = os.WriteFile(filepath.Join(j.Dir, c.ID+".answer"), raw[:len(raw)-1], 0600); err != nil {
		t.Fatal(err)
	}
	if j.execute(ctx, a, c, invoke).Error == "" || calls != 1 {
		t.Fatal("invalid answer accepted")
	}
}

func TestCrashAndMissingAnswerNeverReenterDriver(t *testing.T) {
	a := sampleAccess()
	j := Journal{t.TempDir()}
	c := sale(t)
	var calls atomic.Int32
	invoke := func(_ context.Context, s string, c Command) Reply {
		calls.Add(1)
		return unknown(c.ID)
	}
	var group sync.WaitGroup
	for i := 0; i < 8; i++ {
		group.Add(1)
		go func() {
			defer group.Done()
			if r := j.execute(t.Context(), a, c, invoke); r.Error != "result_not_found" && r.Stop != "unresolved_document" {
				t.Error("required unknown result")
			}
		}()
	}
	group.Wait()
	for _, dir := range []string{j.Dir, t.TempDir()} {
		r := (Journal{dir}).execute(t.Context(), a, Command{Action: "result", ID: c.ID, Device: c.Device}, invoke)
		if calls.Load() != 1 || dir == j.Dir && r.Stop != "unresolved_document" || dir != j.Dir && r.Error != "result_not_found" {
			t.Fatal("called DLL on lookup")
		}
	}
}

func TestRejectMismatchedUntrustedOrExpiredWork(t *testing.T) {
	a := sampleAccess()
	j := Journal{t.TempDir()}
	for _, mutate := range []func(*Command){
		func(c *Command) { c.Request.UUID = a.ID },
		func(c *Command) { c.Device = "other" },
		func(c *Command) { c.Request.Tasks[0]["type"] = "executeScript" },
		func(c *Command) { c.Request.Tasks[0]["items"] = []any{object{"type": "script"}} },
		func(c *Command) { c.Guard = nil },
		func(c *Command) { c.Guard.FN = "111111111111111X" },
		func(c *Command) { c.Guard.Registration = "222222222222222X" },
		func(c *Command) { stamp := time.Now().Add(-time.Second); c.Expires = &stamp },
		func(c *Command) { c.Action = "result" },
	} {
		c := sale(t)
		mutate(&c)
		r := j.execute(t.Context(), a, c, func(context.Context, string, Command) Reply { t.Fatal("entered driver"); return Reply{} })
		if r.Error == "" {
			t.Fatal("accepted invalid job")
		}
	}
}

type fakeDevice struct {
	writes      int
	wrongFN     bool
	openReceipt bool
}

func (d *fakeDevice) receiptClosed() bool { return !d.openReceipt }

func (d *fakeDevice) call(q object, deadline *time.Time) (object, int) {
	switch q["type"] {
	case "getDeviceInfo":
		return object{"deviceInfo": object{"serial": "000123", "secret": "private"}}, 0
	case "getDeviceStatus":
		return object{"deviceStatus": object{"fnPresent": true, "fnFiscal": true, "paperPresent": true, "coverOpened": false, "blocked": false}}, 0
	case "getFnInfo":
		return object{"fnInfo": object{"serial": "1111111111111111"}}, 0
	case "getFnStatus":
		return object{"fnStatus": object{"fiscalDocumentNumber": float64(9)}}, 0
	case "getRegistrationInfo":
		return object{
			"organization": object{"paymentsAddress": "private", "vatin": "1234567890  ", "taxationTypes": []any{"usnIncome"}},
			"device":       object{"registrationNumber": "2222222222222222"},
		}, 0
	case "getShiftStatus":
		return object{"shiftStatus": object{"number": float64(3), "state": "opened"}}, 0
	case "sell", "sellReturn":
		if deadline == nil || !deadline.After(time.Now()) || q["customParameters"] == nil {
			return nil, -1
		}
		d.writes++
		fn := "1111111111111111"
		if d.wrongFN {
			fn = "1111111111111112"
		}
		return object{"fiscalParams": object{"fnNumber": fn, "registrationNumber": "2222222222222222", "fiscalDocumentNumber": float64(10), "total": 12.5}, "operator": "private"}, 0
	}
	return nil, -1
}
func TestNativePreflightAndEvidence(t *testing.T) {
	d := &fakeDevice{}
	c := sale(t)
	if perform(d, "123", c).Error == "" || d.writes != 0 {
		t.Fatal("wrong register")
	}
	c.Guard.Registration = "2222222222222223"
	if perform(d, "000123", c).Error == "" || d.writes != 0 {
		t.Fatal("registration changed")
	}
	for _, action := range []string{"state", "inventory"} {
		r := perform(d, "000123", Command{ID: c.ID, Action: action, Device: c.Device})
		raw, _ := json.Marshal(r)
		if r.Error != "" || strings.Contains(string(raw), "private") {
			t.Fatal("device fields")
		}
	}
	r := perform(d, "000123", sale(t))
	raw, _ := json.Marshal(r)
	if r.Error != "" || r.Data["uuid"] != c.ID || strings.Contains(string(raw), "private") || d.writes != 1 {
		t.Fatal("result")
	}
	d.wrongFN = true
	if perform(d, "000123", sale(t)).Error == "" {
		t.Fatal("accepted wrong FN")
	}
}

func TestReceiptTaxMismatchIsReplayedWithoutWriting(t *testing.T) {
	for _, kind := range []string{"sell", "sellReturn"} {
		a, j, c := sampleAccess(), Journal{t.TempDir()}, sale(t)
		c.Request.Tasks[0]["type"] = kind
		c.Request.Tasks[0]["taxationType"] = "osn"
		d, calls := &fakeDevice{}, 0
		invoke := func(_ context.Context, s string, cmd Command) Reply {
			calls++
			return perform(d, s, cmd)
		}
		for _, cmd := range []Command{c, resultOf(c), c} {
			r := j.execute(t.Context(), a, cmd, invoke)
			if r.ID != c.ID || r.Error != "invalid_response" || r.Data != nil || calls != 1 || d.writes != 0 {
				t.Fatalf("incorrect preflight or replay for %s", kind)
			}
		}
	}
}

func TestUnfinishedReceiptNeverAuthorizesAnotherWrite(t *testing.T) {
	d := &fakeDevice{openReceipt: true}
	if perform(d, "000123", Command{Action: "identify", Device: "rosli"}).Error == "" {
		t.Fatal("approved an unfinished receipt at binding")
	}
	state := perform(d, "000123", Command{Action: "state", Device: "rosli"})
	if state.Data["queueStatus"].(object)["isBlocked"] != true {
		t.Fatal("declared an open receipt idle")
	}
	if perform(d, "000123", sale(t)).Error == "" || d.writes != 0 {
		t.Fatal("wrote with an open receipt")
	}
}
