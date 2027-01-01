package agent

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"
)

func noDevice(t *testing.T) DeviceCall {
	return func(context.Context, string, Command) Reply { t.Fatal("unexpected device call"); return Reply{} }
}
func resultOf(c Command) Command { return Command{ID: c.ID, Device: c.Device, Action: "result"} }
func invokeFake(d driver) DeviceCall {
	return func(_ context.Context, s string, c Command) Reply { return perform(d, s, c) }
}

func TestAuditResultAndIdentity(t *testing.T) {
	a := sampleAccess()
	for _, kind := range []string{"sell", "sellReturn"} {
		j := Journal{t.TempDir()}
		original := func() Command { c := sale(t); c.Request.Tasks[0]["type"] = kind; return c }
		c := original()
		d := &fakeDevice{}
		first := j.execute(t.Context(), a, c, invokeFake(d))
		if first.Error != "" || first.Data == nil || d.writes != 1 {
			t.Fatal("fixture was rejected")
		}
		for _, variant := range []string{"same", "amount", "type", "name", "fn", "different_uuid", "shift", "last_fd", "reg"} {
			t.Run(kind+"/"+variant, func(t *testing.T) {
				changed := original()
				doc := changed.Request.Tasks[0]
				switch variant {
				case "amount":
					doc["total"] = float64(13)
				case "type":
					if kind == "sell" {
						doc["type"] = "sellReturn"
					} else {
						doc["type"] = "sell"
					}
				case "name":
					doc["items"].([]any)[0].(object)["name"] = "second_product"
				case "fn":
					changed.Guard.FN = "1111111111111112"
				case "reg":
					changed.Guard.Registration = "2222222222222223"
				case "shift":
					(*changed.Guard.Shift)++
				case "last_fd":
					(*changed.Guard.FD)++
				case "different_uuid":
					changed.Request.UUID = a.ID
				}
				reply := (Journal{j.Dir}).execute(t.Context(), a, changed, noDevice(t))
				if variant == "same" {
					if reply.Error != "" || reply.Data["uuid"] != c.ID {
						t.Fatal("lost original")
					}
				} else if reply.Data != nil || reply.Error != "invalid_response" {
					t.Fatal("accepted conflicting submission")
				}
			})
		}
		if r := j.execute(t.Context(), a, resultOf(c), noDevice(t)); r.Data["uuid"] != c.ID {
			t.Fatal("original result lost")
		}
		for _, ext := range []string{".intent", ".answer"} {
			raw, err := os.ReadFile(filepath.Join(j.Dir, c.ID+ext))
			if err != nil || strings.Contains(string(raw), "private_product") || strings.Contains(string(raw), a.Token) || strings.Contains(string(raw), "items") {
				t.Fatal("unsafe or missing record")
			}
		}
	}
}

func TestAuditMalformedAck(t *testing.T) {
	a := sampleAccess()
	j := Journal{t.TempDir()}
	doc := sale(t)
	pending := []Reply{j.execute(t.Context(), a, doc, invokeFake(&fakeDevice{}))}
	if pending[0].Data == nil {
		t.Fatal("fixture")
	}
	cases := []struct {
		name string
		code int
		data string
	}{
		{"lost", 0, ""}, {"server_error", 503, ""},
		{"wrong_serial", 200, `{"commands":[],"service_serial":"000111"}`},
		{"invalid_json", 200, `{"commands":`},
		{"two_commands", 200, `{"commands":[{},{}],"service_serial":"000123"}`},
		{"invalid_next_id", 200, `{"commands":[{"id":"invalid"}],"service_serial":"000123"}`},
		{"unknown_action", 200, `{"commands":[{"id":"` + a.ID + `","action":"other","device_id":"rosli"}],"service_serial":"000123"}`},
		{"invalid_result", 200, `{"commands":[{"id":"` + a.ID + `","action":"result","request":{},"device_id":"rosli"}],"service_serial":"000123"}`},
		{"valid_ack", 200, `{"commands":[],"service_serial":"000123"}`},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			cloud := NewCloud()
			cloud.client.Transport = transport(func(req *http.Request) (*http.Response, error) {
				var msg struct{ Results []Reply }
				if json.NewDecoder(req.Body).Decode(&msg) != nil || len(msg.Results) != 1 || msg.Results[0].Data["uuid"] != doc.ID {
					t.Fatal("wrong delivery")
				}
				if c.code == 0 {
					return nil, io.ErrUnexpectedEOF
				}
				return response(c.code, c.data)
			})
			r, status := cloud.step(t.Context(), a, j, pending, noDevice(t))
			if c.name == "valid_ack" {
				if len(r) != 0 || status != 200 {
					t.Fatal("ACK")
				}
			} else if !reflect.DeepEqual(r, pending) || status == 200 {
				t.Fatal("lost reply")
			}
			if saved := (Journal{j.Dir}).execute(t.Context(), a, resultOf(doc), noDevice(t)); saved.Data["uuid"] != doc.ID {
				t.Fatal("lost durable answer")
			}
		})
	}
}

func TestAuditMissingStorage(t *testing.T) {
	j := Journal{filepath.Join(t.TempDir(), "does-not-exist")}
	r := j.execute(t.Context(), sampleAccess(), sale(t), noDevice(t))
	if r.Error != "unavailable" || r.Data != nil {
		t.Fatal("missing pre-call failure")
	}
}

func TestAuditBlockedJournalWrite(t *testing.T) {
	j := Journal{t.TempDir()}
	a := sampleAccess()
	c := sale(t)
	d := &fakeDevice{}
	r := j.execute(t.Context(), a, c, func(ctx context.Context, s string, cmd Command) Reply {
		value := perform(d, s, cmd)
		if err := os.Mkdir(filepath.Join(j.Dir, c.ID+".answer"), 0700); err != nil {
			t.Fatal(err)
		}
		return value
	})
	later := j.execute(t.Context(), a, resultOf(c), noDevice(t))
	if d.writes != 1 || r.Stop != "unresolved_document" || later.Stop != "unresolved_document" {
		t.Fatal("unknown outcome required")
	}
}

func TestLegacyAnswerIsOnlyAvailableByResult(t *testing.T) {
	a := sampleAccess()
	j := Journal{t.TempDir()}
	c := sale(t)
	// Reproduce the checksum bytes of 1.0.0 independently of the current type.
	old := struct {
		Binding  string
		Reply    Reply
		Checksum string
	}{a.Public + "/" + a.Serial + "/" + a.Device, perform(&fakeDevice{}, a.Serial, c), ""}
	data, _ := json.Marshal(old)
	old.Checksum = fmt.Sprintf("%x", sha256.Sum256(data))
	data, _ = json.Marshal(old)
	if err := persist(filepath.Join(j.Dir, c.ID+".answer"), data); err != nil {
		t.Fatal(err)
	}
	if j.execute(t.Context(), a, c, noDevice(t)).Error != "invalid_response" {
		t.Fatal("unverifiable legacy submit")
	}
	if j.execute(t.Context(), a, resultOf(c), noDevice(t)).Data["uuid"] != c.ID {
		t.Fatal("missing legacy answer")
	}
}

type stateDevice struct {
	fakeDevice
	receipt, document uint
	available         bool
}

func (d *stateDevice) receiptClosed() bool { return registerIdle(d.receipt, d.document, d.available) }
func (d *stateDevice) call(q object, deadline *time.Time) (object, int) {
	if q["type"] == "getFnDocument" {
		return object{"documentTLV": copyReceipt(8)}, 0
	}
	if deadline != nil {
		d.writes++
		return nil, -1
	}
	return d.fakeDevice.call(q, nil)
}
func TestActiveReportBlocksAllWrites(t *testing.T) {
	for _, state := range []stateDevice{{document: 6, available: true}, {document: 5, available: true}, {receipt: 1, available: true}, {}, {available: true}} {
		for _, kind := range []string{"sell", "sellReturn", "openShift", "closeShift", "printFnDocument", "nonFiscal"} {
			c := sale(t)
			doc := c.Request.Tasks[0]
			doc["type"] = kind
			switch kind {
			case "nonFiscal":
				c.Action = "test_print"
				c.Serial = sampleAccess().Serial
				c.Guard = nil
				c.Request.Tasks[0] = object{"type": kind, "items": []any{object{"type": "text"}}}
			case "sell", "sellReturn":
			case "printFnDocument":
				c = numberedCopy(t, 8, 9)
			default:
				delete(doc, "items")
			}
			d := state
			stateReply := perform(&d, sampleAccess().Serial, Command{Action: "state", Device: c.Device})
			idle := state.available && state.document == 0 && state.receipt == 0
			if stateReply.Data["queueStatus"].(object)["isBlocked"] == idle {
				t.Fatal("wrong readiness")
			}
			perform(&d, sampleAccess().Serial, c)
			if !idle && d.writes != 0 || idle && kind != "openShift" && d.writes != 1 {
				t.Fatalf("incorrect gate for %s (%+v)", kind, state)
			}
		}
	}
}

func TestStopRequiresOwnAckAndEmptyBatch(t *testing.T) {
	a := sampleAccess()
	j := Journal{t.TempDir()}
	doc := sale(t)
	pending := []Reply{j.execute(t.Context(), a, doc, func(context.Context, string, Command) Reply { return unknown(doc.ID) })}
	if pending[0].Stop != "unresolved_document" {
		t.Fatal("missing cause")
	}
	for _, ack := range []string{"", a.ID, doc.ID} {
		commands := "[]"
		if ack == doc.ID {
			commands = `[{"action":"result","device_id":"rosli","id":"` + doc.ID + `"}]`
		}
		cloud := NewCloud()
		cloud.client.Transport = transport(func(req *http.Request) (*http.Response, error) {
			return response(200, fmt.Sprintf(`{"service_serial":"000123","commands":%s,"stop_ack":"%s"}`, commands, ack))
		})
		retained, status := cloud.step(t.Context(), a, j, pending, noDevice(t))
		if !reflect.DeepEqual(retained, pending) || status == 200 {
			t.Fatal("accepted wrong ack")
		}
	}
	cloud := NewCloud()
	cloud.client.Transport = transport(func(req *http.Request) (*http.Response, error) {
		return response(200, fmt.Sprintf(`{"service_serial":"000123","commands":[],"stop_ack":"%s"}`, doc.ID))
	})
	if r, status := cloud.step(t.Context(), a, j, pending, noDevice(t)); len(r) != 0 || status != 200 {
		t.Fatal("did not accept exact ack")
	}
}

func TestLostAckThenMalformedPacketThenRecovery(t *testing.T) {
	a := sampleAccess()
	c := sale(t)
	j := Journal{t.TempDir()}
	d := &fakeDevice{}
	r := j.execute(t.Context(), a, c, invokeFake(d))
	pending := []Reply{r}
	calls := 0
	cloud := NewCloud()
	cloud.client.Transport = transport(func(req *http.Request) (*http.Response, error) {
		calls++
		var body struct{ Results []Reply }
		if json.NewDecoder(req.Body).Decode(&body) != nil || len(body.Results) != 1 || fingerprint(body.Results[0]) != fingerprint(r) {
			t.Fatal("changed delivery")
		}
		switch calls {
		case 1:
			return nil, io.ErrUnexpectedEOF
		case 2:
			return response(200, `{"service_serial":"000123","commands":[{"id":"invalid"}]}`)
		default:
			return response(200, `{"service_serial":"000123","commands":[]}`)
		}
	})
	for range 3 {
		pending, _ = cloud.step(t.Context(), a, j, pending, noDevice(t))
	}
	if calls != 3 || len(pending) != 0 || d.writes != 1 {
		t.Fatal("wrong delivery or repeated USB")
	}
}
