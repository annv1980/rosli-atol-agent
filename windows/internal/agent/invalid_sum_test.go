package agent

import (
	"context"
	"testing"
	"testing/synctest"
	"time"
)

// Model a real numeric driver error with no result field. A task may be
// disputed even if the device recorded a document before losing the response.
type invalidSumDevice struct {
	successiveSales
	attempts int
	recorded bool
}

func (d *invalidSumDevice) call(task object, deadline *time.Time) (object, int) {
	if deadline != nil && d.attempts == 0 {
		d.attempts++
		if d.recorded {
			d.last++
		}
		return nil, 16
	}
	return d.successiveSales.call(task, deadline)
}

func TestRunInvalidSumReadsArchiveOnlyOnOriginalResult(t *testing.T) {
	for _, kind := range []string{"sell", "sellReturn"} {
		for _, fault := range []string{"recorded", "no_fd", "foreign", "lookup_error", "other_amount", "different_date"} {
			t.Run(kind+"/"+fault, func(t *testing.T) {
				synctest.Test(t, func(t *testing.T) {
					a, j := sampleAccess(), Journal{t.TempDir()}
					first, next := sale(t), sale(t)
					first.Request.Tasks[0]["type"] = kind
					next.ID, next.Request.UUID = a.ID, a.ID
					original := resultOf(first)
					d := &invalidSumDevice{successiveSales: successiveSales{last: 9}, recorded: fault != "no_fd"}
					e := specimen(first.ID, kind == "sellReturn")
					e.documentDate = e.fn["1012"].(string)
					switch fault {
					case "no_fd":
						e.fd = 0
					case "foreign":
						e.foreignEcho(t, next.ID)
						e.binaryFault = "foreign_binary"
					case "lookup_error":
						e.code = 199
					case "other_amount":
						e.fn["1020"] = 13.0
					case "different_date":
						e.documentDate = "2026-12-27T15:11:01+03:00"
					}
					reads, writes := 0, 0
					invoke := func(_ context.Context, s string, c Command) Reply {
						if c.Action == "submit" {
							writes++
							return perform(d, s, c)
						}
						if c.Action != "recover" || c.ID != first.ID || c.Request != nil || c.check == nil {
							t.Fatal("unexpected device call")
						}
						reads++
						e.p.FD = d.last
						return inspectReceipt(e, s, c, *c.check)
					}
					rejected := func(r Reply) {
						if fingerprint(r) != fingerprint(driverFailure(first.ID, 16)) {
							t.Fatal("changed the original error or manufactured a result")
						}
					}
					runSession(t, a, j, invoke, exchangeTurn{issue: &first}, exchangeTurn{receive: rejected, lost: true}, exchangeTurn{receive: rejected})
					if reads != 0 || writes != 1 {
						t.Fatal("no lookup was requested")
					}
					*next.Guard.FD = d.last
					runSession(t, a, Journal{j.Dir}, invoke, exchangeTurn{issue: &next}, exchangeTurn{receive: func(r Reply) {
						if r.Data["uuid"] != next.ID {
							t.Fatal("independent receipt blocked")
						}
					}})
					i, ok := readIntent(j.Dir+"/"+first.ID, a.Public+"/"+a.Serial+"/"+a.Device, first.ID)
					if !ok {
						t.Fatal("missing intent")
					}
					check := func(r Reply) {
						if fault == "recorded" {
							if !verifiedRecovery(r, a.Serial, i) {
								t.Fatal("exact numbered receipt not recovered")
							}
						} else {
							rejected(r)
						}
					}
					runSession(t, a, Journal{j.Dir}, invoke, exchangeTurn{issue: &original}, exchangeTurn{receive: check, lost: true}, exchangeTurn{receive: check})
					if reads != 1 || writes != 2 || d.attempts != 1 || d.writes != 1 || d.last != *next.Guard.FD+1 {
						t.Fatalf("reads=%d submissions=%d A=%d B=%d head=%d", reads, writes, d.attempts, d.writes, d.last)
					}
					if fault == "recorded" {
						runSession(t, a, Journal{j.Dir}, noDevice(t), exchangeTurn{issue: &original}, exchangeTurn{receive: check})
					}
				})
			})
		}
	}
}

func TestRunOtherFailuresAreNotDriverCode16(t *testing.T) {
	for _, variant := range []string{"explicit_null", "other_code", "additional_fields", "string"} {
		t.Run(variant, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				a, j, c := sampleAccess(), Journal{t.TempDir()}, sale(t)
				r := driverFailure(c.ID, 16)
				task := r.Data["results"].([]object)[0]
				switch variant {
				case "explicit_null":
					task["result"] = nil
				case "other_code":
					task["error"] = object{"code": 17}
				case "additional_fields":
					task["error"] = object{"code": 16, "extra": true}
				case "string":
					task["error"] = object{"code": "16"}
				}
				verify := func(received Reply) {
					if fingerprint(received) != fingerprint(r) {
						t.Fatal("altered provider reply")
					}
				}
				runSession(t, a, j, func(_ context.Context, s string, cmd Command) Reply { return r }, exchangeTurn{issue: &c}, exchangeTurn{receive: verify})
				query := resultOf(c)
				runSession(t, a, Journal{j.Dir}, noDevice(t), exchangeTurn{issue: &query}, exchangeTurn{receive: verify})
			})
		})
	}
}
