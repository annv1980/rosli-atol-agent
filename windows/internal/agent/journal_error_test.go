package agent

import (
	"context"
	"testing"
	"testing/synctest"
)

func TestJournal199OnlyRecoversByExactUUIDAndNumberedFN(t *testing.T) {
	for _, kind := range []string{"sell", "sellReturn"} {
		for _, mode := range []string{"tlv", "guid", "reverse", "binary", "date", "other", "contradiction", "process", "process_no_fd"} {
			t.Run(kind+"/"+mode, func(t *testing.T) {
				synctest.Test(t, func(t *testing.T) {
					a, j := sampleAccess(), Journal{t.TempDir()}
					c, b := sale(t), sale(t)
					c.Request.Tasks[0]["type"] = kind
					b.ID, b.Request.UUID = a.ID, a.ID
					e := specimen(c.ID, kind == "sellReturn")
					e.documentDate = e.fn["1012"].(string)
					e.journalCode = 199
					switch mode {
					case "guid":
						e.code = 199
					case "reverse":
						e.reverseCode = 199
					case "binary":
						e.binaryFault = "missing_binary"
					case "date":
						e.documentDate = ""
					case "other":
						e.journalCode = 44
					case "contradiction":
						e.journalCode = 0
						e.ej["1020"] = 11.0
					case "process":
						e.journalCode = 0
					case "process_no_fd":
						e.fd = 0
						e.p.FD = 9
					}
					calls, reads := 0, 0
					original := resultOf(c)
					process := mode == "process" || mode == "process_no_fd"
					invoke := func(_ context.Context, s string, cmd Command) Reply {
						if cmd.ID != c.ID {
							t.Fatal("wrong UUID")
						}
						if cmd.Action == "submit" {
							calls++
							if process {
								return driverFailure(c.ID, 199)
							}
							return unknown(c.ID)
						}
						if cmd.Action != "recover" || cmd.Request != nil || cmd.check == nil {
							t.Fatal("unexpected action")
						}
						reads++
						return inspectReceipt(e, s, cmd, *cmd.check)
					}
					initial := func(r Reply) {
						if process {
							if fingerprint(r) != fingerprint(driverFailure(c.ID, 199)) {
								t.Fatal("lost 199")
							}
						} else if r.Stop != "unresolved_document" {
							t.Fatal("missing stop")
						}
					}
					ack := c.ID
					if process {
						ack = ""
					}
					runSession(t, a, j, invoke, exchangeTurn{issue: &c}, exchangeTurn{receive: initial, stopAck: ack})
					i, ok := readIntent(j.Dir+"/"+c.ID, a.Public+"/"+a.Serial+"/"+a.Device, c.ID)
					if !ok {
						t.Fatal("intent")
					}
					if mode == "tlv" {
						if _, ok := verifyOriginal(e, a.Serial, i); ok {
							t.Fatal("fallback authorized printing")
						}
					}
					valid := mode == "tlv" || mode == "process"
					if valid {
						ack = ""
					}
					verify := func(r Reply) {
						if valid {
							if !verifiedRecovery(r, a.Serial, i) || r.JournalError != 199 {
								t.Fatal("missing independent evidence or code")
							}
						} else if process {
							initial(r)
						} else {
							want := 199
							if mode == "other" || mode == "contradiction" {
								want = 0
							}
							if r.Stop != "unresolved_document" || r.Data != nil || r.JournalError != want {
								t.Fatal("invented journal result")
							}
						}
					}
					runSession(t, a, Journal{j.Dir}, invoke, exchangeTurn{issue: &original}, exchangeTurn{receive: verify, lost: true}, exchangeTurn{receive: verify, stopAck: ack})
					d := &successiveSales{last: e.p.FD}
					*b.Guard.FD = d.last
					runSession(t, a, j, func(_ context.Context, s string, cmd Command) Reply { return perform(d, s, cmd) }, exchangeTurn{issue: &b}, exchangeTurn{receive: func(r Reply) {
						if r.Data["uuid"] != b.ID {
							t.Fatal("B blocked")
						}
					}})
					e.p.FD = d.last
					if valid {
						runSession(t, a, j, noDevice(t), exchangeTurn{issue: &original}, exchangeTurn{receive: verify})
					}
					if calls != 1 || reads != 1 || d.writes != 1 {
						t.Fatal("wrong number of operations")
					}
					if mode == "guid" {
						e.code = 0
						runSession(t, a, j, invoke, exchangeTurn{issue: &original}, exchangeTurn{receive: func(r Reply) {
							if !verifiedRecovery(r, a.Serial, i) {
								t.Fatal("transient error persisted")
							}
						}})
						if calls != 1 || reads != 2 {
							t.Fatal("transient failure reissued A")
						}
					}
				})
			})
		}
	}
}
