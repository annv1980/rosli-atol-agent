package relay

import (
	"bytes"
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"os"
	"strings"
	"testing"
)

const nativeRegTest = "0000000000000001"
const nativeDate = "2026-12-27T01:03:00+03:00"

type simulatedUSB struct {
	docs                   []object
	reads                  int
	change                 func(object)
	receipt, journal, code int
}

func (d *simulatedUSB) receiptType() (int, int) { return d.receipt, 0 }
func (d *simulatedUSB) find(string) (int, int)  { return d.journal, d.code }
func (d *simulatedUSB) result(recovered bool) object {
	i := len(d.docs)
	return object{"fiscalParams": object{"registrationNumber": nativeRegTest, "fnNumber": sampleFN, "fiscalDocumentSign": "123456", "fiscalDocumentDateTime": nativeDate, "fiscalDocumentNumber": float64(42 + i), "shiftNumber": float64(4), "fiscalReceiptNumber": float64(i - 1), "total": float64(1)}, "warnings": object{"recovered": recovered}, "private": "must not persist"}
}

func (d *simulatedUSB) recoverFD(fd int) (object, int) {
	d.reads++
	if fd != 42+len(d.docs) {
		return nil, 123
	}
	return d.result(true), 0
}
func (d *simulatedUSB) call(doc object, start func()) (object, int) {
	i := len(d.docs)
	n := float64(i - 1)
	shift, state := float64(4), "opened"
	if i == 0 {
		shift, state, n = 3, "closed", 0
	}
	if i == 4 {
		state, n = "closed", 2
	}
	switch doc["type"] {
	case "getDeviceInfo":
		return object{"deviceInfo": object{"serial": "123456789"}}, 0
	case "getDeviceStatus":
		return object{"deviceStatus": object{"fnPresent": true, "fnFiscal": true, "paperPresent": true, "blocked": false, "coverOpened": false}}, 0
	case "getShiftStatus":
		return object{"shiftStatus": object{"number": shift, "state": state}}, 0
	case "getFnInfo":
		return object{"fnInfo": object{"serial": sampleFN, "version": "fn 2.06/999", "execution": "Эмулятор ФН с поддержкой ФФД 1.2"}}, 0
	case "getFnStatus":
		return object{"fnStatus": object{"fiscalDocumentNumber": float64(42 + i), "fiscalReceiptNumber": n}}, 0
	case "getRegistrationInfo":
		return object{"device": object{"registrationNumber": nativeRegTest, "offlineMode": true, "paymentsPlace": "private"}, "organization": object{"vatin": "9900000000", "taxationTypes": []any{"usnIncome"}, "paymentsAddress": "private"}}, 0

	}
	if i >= 4 || doc["type"] != trainingKinds[i] || start == nil {
		return nil, 100
	}
	start()
	d.docs = append(d.docs, doc)
	return d.result(false), 0
}

func (d *simulatedUSB) lastSummary(fd, index int) (nativeReceipt, int) {
	if fd != 42+len(d.docs) || index != len(d.docs)-1 {
		return nativeReceipt{}, -10
	}
	return nativeReceipt{"123456", nativeDate}, 0
}
func (d *simulatedUSB) receiptRecords(fd int) (object, int) {
	tags := object{"kind": uint(4), "1040": float64(42 + len(d.docs)), "1041": sampleFN, "1037": nativeRegTest, "1038": float64(4), "1077": "00000001E240", "1012": nativeDate}
	if d.change != nil {
		d.change(tags)
	}
	return tags, 0
}
func (d *simulatedUSB) lastJournal() (object, int) {
	i := len(d.docs)
	if i != 2 && i != 3 {
		return nil, 199
	}
	n := float64(i - 1)
	attr := d.docs[i-1]["items"].([]any)[1].(object)
	tags := object{"1040": float64(0), "1041": sampleFN, "1037": nativeRegTest, "1038": float64(4), "1042": n, "1054": n, "fiscalDocumentType": "receipt",
		"1084": object{"1085": attr["name"], "1086": attr["value"]}, "1020": float64(1), "1031": float64(1), "1077": "FFFFFFFFFFFF", "1012": nativeDate,
		"1059": []any{object{"1030": "ТЕСТ Росли", "1023": float64(1), "1079": float64(1), "1043": float64(1)}}}
	if d.change != nil {
		d.change(tags)
	}
	return tags, 0
}

func testNative(t *testing.T, d *simulatedUSB, path string) *nativeSession {
	t.Helper()
	f, e := os.OpenFile(path, os.O_CREATE|os.O_APPEND|os.O_RDWR, 0600)
	if e != nil {
		t.Fatal(e)
	}
	t.Cleanup(func() { f.Close() })
	s := nativeSupervisor(f, "12345678-2222-4333-8444-555555555555", "smooth", "123456789")
	if s == nil {
		return nil
	}
	target := nativeTarget{s.serial, fmt.Sprintf("%x", sha256.Sum256([]byte("verification/20261225/"+sampleFN)))}
	s.invoke = func(j nativeJob, record func(nativeAnswer) bool) nativeAnswer {
		if !authorizedJob(path, s.trial, s.mode, j) {
			t.Fatalf("worker rejected %s for slot %d", j.Action, j.Index)
		}
		return target.handle(d, j, func(event string) {
			if !record(nativeAnswer{Event: event}) {
				t.Fatal("failed signal")
			}
		})
	}
	if s.base == 0 && s.check() == nil {
		t.Fatal("initial")
	}
	return s
}

func nativePoll(i int) command {
	return command{Action: "result", Device: benchDevice, ID: trialCommand(i).ID}
}
func TestNativeFullCycleAndLostWorker(t *testing.T) {
	for _, lost := range []int{-1, 1, 2} {
		path := t.TempDir() + "/test"
		d := &simulatedUSB{code: 199}
		s := testNative(t, d, path)
		for i := range trainingKinds {
			c := trialCommand(i)
			if i == lost {
				// Persist the intent. The child finishes the call but never sends its proof.
				if !s.save("intent", c.ID, nativeAnswer{}) {
					t.Fatal("intent")
				}
				a := s.invoke(nativeJob{Action: "submit", Task: &c, ID: c.ID, Index: i, Base: 42, Shift: 4}, func(nativeAnswer) bool { return true })
				if a.Error != "" {
					t.Fatal(a.Error)
				}
				s = testNative(t, d, path)
				if s.response(c) != nil {
					t.Fatal("resubmitted after restart")
				}
			} else if s.response(c) == nil {
				t.Fatal("submit", i, s.err)
			}
			if i == 1 || i == 2 {
				doc := d.docs[i]
				param := doc["customParameters"].([]object)[0]
				user := doc["items"].([]any)[1].(object)
				if param["id"] != 100 || param["value"] != "{"+strings.ToUpper(c.ID)+"}" || user["print"] != false || user["value"] != c.ID || user["name"] != "Росли" {
					t.Fatal("wrong UUID")
				}
			}
			first := s.response(nativePoll(i))
			if first == nil {
				t.Fatal("result", i, s.err)
			}
			s = testNative(t, d, path)
			second := s.response(nativePoll(i))
			a, _ := json.Marshal(first)
			b, _ := json.Marshal(second)
			if !bytes.Equal(a, b) || len(d.docs) != i+1 {
				t.Fatal("replay changed")
			}
		}
		s.process(&relay{}, nil)
		if !s.stopped || s.err != "" || d.reads > 1 || lost > 0 && d.reads != 1 {
			t.Fatal("unexpected final state")
		}
		b, _ := os.ReadFile(path)
		for _, key := range []string{"private", "documentTLV", "operator", "ТЕСТ", "must not persist"} {
			if bytes.Contains(b, []byte(key)) {
				t.Fatal(key)
			}
		}
	}
}

func TestNativeUncertainStopsAtOriginalSale(t *testing.T) {
	for _, key := range []string{"1084", "1040", "1041", "1042", "1054", "1038", "1037", "1012", "1077", "1020", "1031", "1059", "fiscalDocumentType", "journal", "open", "missing", "wrong-sign", "wrong-uuid"} {
		t.Run(key, func(t *testing.T) {
			d := &simulatedUSB{code: 199}
			path := t.TempDir() + "/test"
			s := testNative(t, d, path)
			if s.response(trialCommand(0)) == nil {
				t.Fatal("open")
			}
			c := trialCommand(1)
			if !s.save("intent", c.ID, nativeAnswer{}) {
				t.Fatal("intent")
			}
			doc := nativeJob{ID: c.ID, Task: &c, Index: 1}
			if key != "missing" {
				d.docs = append(d.docs, doc.document())
			}
			switch key {
			case "journal":
				d.journal, d.code = 43, 0
			case "open":
				d.receipt = 1
			case "missing":
			case "wrong-sign":
				d.change = func(tags object) { tags["1077"] = "00000001E241" }
			case "wrong-uuid":
				d.change = func(tags object) {
					if p, ok := tags["1084"].(object); ok {
						p["1086"] = trialCommand(2).ID
					}
				}
			default:
				d.change = func(tags object) { delete(tags, key) }
			}
			old := len(d.docs)
			s = testNative(t, d, path)
			if s.response(nativePoll(1)) != nil || s.err == "" || !testNative(t, d, path).stopped || len(d.docs) != old {
				t.Fatal("accepted uncertain receipt")
			}
		})
	}
}

func TestNativeCorruptOrUnwritableLedger(t *testing.T) {
	d := &simulatedUSB{code: 199}
	path := t.TempDir() + "/test"
	s := testNative(t, d, path)
	if _, err := s.file.WriteString("{"); err != nil {
		t.Fatal(err)
	}
	s.file.Close()
	if testNative(t, d, path) != nil || s.response(trialCommand(0)) != nil || len(d.docs) != 0 {
		t.Fatal("unsafe dispatch")
	}
}
