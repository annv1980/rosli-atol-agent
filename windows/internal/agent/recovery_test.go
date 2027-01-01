package agent

import (
	"bytes"
	"context"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"maps"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

type evidenceDevice struct {
	p            position
	guid         string
	echo         []byte
	reverse      []byte
	reverseCode  int
	documentDate string
	journalCode  int
	binaryFault  string
	fd, code     int
	fn, ej       object
	move         bool
	reads        int
}

func (d *evidenceDevice) position() (position, bool) {
	d.reads++
	if d.move && d.reads > 1 {
		d.p.FD++
	}
	return d.p, true
}
func (d *evidenceDevice) byGUID(id string) (int, []byte, int) {
	if id != d.guid {
		return 0, nil, 199
	}
	if d.echo != nil {
		return d.fd, d.echo, d.code
	}
	guid, _ := hex.DecodeString(strings.ReplaceAll(id, "-", ""))
	return d.fd, guid, d.code
}
func (d *evidenceDevice) byGUIDBytes(key []byte) (int, []byte, int) {
	want, _ := hex.DecodeString(strings.ReplaceAll(d.guid, "-", ""))
	if !bytes.Equal(key, want) || d.binaryFault == "missing_binary" {
		return 0, nil, 199
	}
	if d.binaryFault == "different_fd" {
		return d.fd + 1, key, 0
	}
	if d.binaryFault == "different_binary" {
		key[0] ^= 1
	}
	if d.binaryFault == "foreign_binary" {
		return d.fd, d.echo, 0
	}
	return d.fd, key, 0
}
func (d *evidenceDevice) byNumber(fd int) ([]byte, string, int) {
	if fd != d.fd {
		return nil, "", 199
	}
	return d.reverse, d.documentDate, d.reverseCode
}
func (d *evidenceDevice) archive(fd int) (object, bool) { return d.fn, d.fn != nil && fd == d.fd }
func (d *evidenceDevice) journal() (object, int)        { return d.ej, d.journalCode }

// Two consistent but foreign successes from the test double. No 1084 and
// no change to receipt type, total, FD or requested string ID.
func (d *evidenceDevice) foreignEcho(t *testing.T, other string) {
	t.Helper()
	if _, present := d.fn["1084"]; present || other == d.guid {
		t.Fatal("not a same-total foreign fixture")
	}
	value, err := hex.DecodeString(strings.ReplaceAll(other, "-", ""))
	if err != nil || len(value) != 16 {
		t.Fatal("bad fixture GUID")
	}
	d.echo = value
	d.reverse = value
}

func specimen(id string, refund bool) *evidenceDevice {
	p := position{"000123", "1111111111111111", "2222222222222222", 3, 10}
	tags := object{"1040": float64(10), "1041": p.FN, "1037": p.Registration, "1038": float64(3), "1042": float64(1),
		"1054": float64(1), "1020": 12.5, "1012": "2026-12-27T15:11:00+03:00", "1077": "00000001E240"}
	if refund {
		tags["1054"] = float64(2)
	}
	reverse, _ := hex.DecodeString(strings.ReplaceAll(id, "-", ""))
	return &evidenceDevice{p: p, guid: id, reverse: reverse, fd: 10, fn: tags, ej: maps.Clone(tags)}
}

func TestJournalKeysRequireIndependentConfirmation(t *testing.T) {
	const id = "00112233-4455-4677-8899-aabbccddeeff"
	d := specimen(id, false)
	d.echo = []byte{0x00, 0x11, 0x22, 0x33, 0x44, 0x55, 0x46, 0x77, 0x88, 0x99, 0xaa, 0xbb, 0xcc, 0xdd, 0xee, 0xff}
	if entry, ok := locateReceipt(d, id); !ok || entry.FD != d.fd {
		t.Fatal("model confirmed both keys for the requested FD")
	}
	d.binaryFault = "foreign_binary"
	// All three responses agree, but do not match the application key.
	d.echo[0], d.echo[3] = d.echo[3], d.echo[0]
	d.reverse = bytes.Clone(d.echo)
	if _, ok := locateReceipt(d, id); ok {
		t.Fatal("accepted a different 16-byte key")
	}
	d.echo = make([]byte, 16)
	d.reverse = bytes.Clone(d.echo)
	if _, ok := locateReceipt(d, id); ok {
		t.Fatal("accepted an empty GUID")
	}
}

func TestOnlyOneCorrelatedDocumentRecovers(t *testing.T) {
	for _, refund := range []bool{false, true} {
		for _, fault := range []string{"", "no_fd", "two_fds", "other_uuid", "wrong_reverse", "reverse_missing", "reverse_199", "missing_binary", "different_binary", "different_fd", "199", "another_sale", "wrong_tag", "different_fn", "serial", "amount", "type", "date", "missing", "different_sign", "zero_fd", "moved", "lost_journal", "damaged_answer", "disk_full"} {
			t.Run(fmt.Sprintf("refund=%t/%s", refund, fault), func(t *testing.T) {
				c := sale(t)
				a := sampleAccess()
				if refund {
					c.Request.Tasks[0]["type"] = "sellReturn"
				}
				j := Journal{t.TempDir()}
				path := filepath.Join(j.Dir, c.ID)
				d := specimen(c.ID, refund)
				writes := 0
				r := j.execute(t.Context(), a, c, func(_ context.Context, s string, cmd Command) Reply {
					writes++
					if cmd.Action != "submit" {
						t.Fatal("wrong initial action")
					}
					return unknown(cmd.ID)
				})
				if r.Stop != "unresolved_document" {
					t.Fatal("no cause")
				}
				switch fault {
				case "no_fd":
					d.p.FD--
					d.fd = 0
				case "two_fds":
					d.p.FD++
					d.fd++
				case "other_uuid":
					d.guid = a.ID
				case "missing_binary", "different_fd", "different_binary":
					d.binaryFault = fault
				case "wrong_reverse":
					d.reverse[0] ^= 1
				case "reverse_missing":
					d.reverse = nil
				case "reverse_199":
					d.reverseCode = 199
				case "199":
					d.code = 199
				case "another_sale":
					d.fd--
				case "wrong_tag":
					d.ej["1084"] = object{"1085": "Росли", "1086": a.ID}
					d.fn["1084"] = d.ej["1084"]
				case "different_fn":
					d.p.FN = "1111111111111112"
					d.ej["1041"] = d.p.FN
					d.fn["1041"] = d.p.FN
				case "serial":
					d.p.Serial = "000124"
				case "amount":
					d.ej["1020"] = 13.0
					d.fn["1020"] = 13.0
				case "type":
					d.ej["1054"] = 3.0
					d.fn["1054"] = 3.0
				case "date":
					d.ej["1012"] = "bad"
					d.fn["1012"] = "bad"
				case "missing":
					d.ej = nil
				case "different_sign":
					d.ej["1077"] = "00000001E241"
				case "zero_fd":
					d.ej["1040"] = 0.0
				case "moved":
					d.move = true
				case "lost_journal":
					j = Journal{t.TempDir()}
				case "damaged_answer":
					if err := persist(path+".answer", []byte("{")); err != nil {
						t.Fatal(err)
					}
				case "disk_full":
					if err := os.Mkdir(path+".recovered", 0700); err != nil {
						t.Fatal(err)
					}
				}
				cloud := NewCloud()
				cloud.client.Transport = transport(func(*http.Request) (*http.Response, error) {
					return response(200, fmt.Sprintf(`{"service_serial":"000123","commands":[{"action":"result","id":"%s","device_id":"rosli"}]}`, c.ID))
				})
				read := func(_ context.Context, s string, cmd Command) Reply {
					if cmd.Action != "recover" || cmd.Request != nil || cmd.ID != c.ID || cmd.check == nil {
						t.Fatal("unexpected write or missing intent")
					}
					return inspectReceipt(d, s, cmd, *cmd.check)
				}
				got, status := cloud.step(t.Context(), a, Journal{j.Dir}, nil, read)
				if status != 200 || len(got) != 1 || writes != 1 {
					t.Fatal("exchange")
				}
				if fault != "" && fault != "damaged_answer" {
					if got[0].Data != nil || got[0].Stop == "" && got[0].Error == "" {
						t.Fatal("false proof")
					}
					return
				}
				raw, _ := json.Marshal(got[0])
				if got[0].Data["uuid"] != c.ID || !strings.Contains(string(raw), `"fiscalDocumentNumber":10`) || !strings.Contains(string(raw), `"notPrinted":true`) || strings.Contains(string(raw), "1040") {
					t.Fatal("unsafe or missing proof")
				}
				after, _ := cloud.step(t.Context(), a, Journal{j.Dir}, nil, noDevice(t))
				if len(after) != 1 || fingerprint(after[0]) != fingerprint(got[0]) {
					t.Fatal("lost proof after restart")
				}
				if fault == "damaged_answer" {
					saved, _ := os.ReadFile(path + ".answer")
					if string(saved) != "{" {
						t.Fatal("overwrote damaged record")
					}
				}
			})
		}
	}
}
