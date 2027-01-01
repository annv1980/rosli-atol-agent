package agent

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"testing"
)

func TestInstallerChecksReadOnlyEvidenceWithoutResubmission(t *testing.T) {
	for _, scenario := range []string{"known", "legacy", "legacy incomplete", "foreign", "partial", "lost", "still printing", "paper finished", "mixed", "orphan", "damaged answer", "empty", "no folder"} {
		t.Run(scenario, func(t *testing.T) {
			j := Journal{Dir: t.TempDir()}
			a := sampleAccess()
			c := sale(t)
			path := filepath.Join(j.Dir, c.ID)
			binding := a.Public + "/" + a.Serial + "/" + a.Device
			success := func(_ context.Context, _ string, cmd Command) Reply {
				return Reply{ID: cmd.ID, Data: object{"uuid": cmd.ID}}
			}
			switch scenario {
			case "no folder":
				j.Dir = path
			case "empty":
			case "partial":
				persist(path+".intent", []byte("{"))
			case "orphan":
				persist(path+".continue", []byte("unknown"))
			case "legacy", "legacy incomplete":
				persist(path+".intent", []byte(binding))
				if scenario == "legacy" {
					rec := record{Binding: binding, Reply: success(context.Background(), a.Serial, c)}
					rec.Checksum = rec.checksum()
					raw, _ := json.Marshal(rec)
					persist(path+".answer", raw)
				}
			case "lost":
				j.execute(context.Background(), a, c, func(_ context.Context, _ string, cmd Command) Reply { return unknown(cmd.ID) })
			default:
				j.execute(context.Background(), a, c, success)
				switch scenario {
				case "foreign":
					a.Device = "other"
				case "damaged answer":
					os.WriteFile(path+".answer", []byte("corrupt"), 0600)
				case "mixed":
					os.WriteFile(path+".intent", []byte(binding), 0600)
				case "still printing", "paper finished":
					persist(path+".paper", []byte(fingerprint("fixture")))
					if scenario == "paper finished" {
						persist(path+".paper.end", nil)
					}
				}
			}
			want := scenario == "known" || scenario == "legacy" || scenario == "empty" || scenario == "paper finished"
			before, _ := os.ReadDir(j.Dir)
			if ReadyForReplacement(j.Dir, a) != want {
				t.Fatal("wrong readiness")
			}
			after, _ := os.ReadDir(j.Dir)
			if len(before) != len(after) {
				t.Fatal("installer changed state")
			}
		})
	}
}

func TestInstallerDistinguishesDeliveryFromItsAcknowledgement(t *testing.T) {
	for _, mode := range []string{"waiting", "acknowledged", "different answer", "missing marker", "mismatched ack", "nonempty marker", "nonempty ack", "malformed", "older stop", "recovered waiting", "recovered acknowledged"} {
		t.Run(mode, func(t *testing.T) {
			j := Journal{Dir: t.TempDir()}
			a, c := sampleAccess(), sale(t)
			path := filepath.Join(j.Dir, c.ID) + ".delivery-"
			mark := func(name string, data []byte) {
				t.Helper()
				if err := persist(path+name, data); err != nil {
					t.Fatal(err)
				}
			}
			recovering := mode == "older stop" || mode == "recovered waiting" || mode == "recovered acknowledged"
			r := j.execute(t.Context(), a, c, func(_ context.Context, _ string, cmd Command) Reply {
				if recovering {
					return unknown(cmd.ID)
				}
				return Reply{ID: cmd.ID, Data: object{"uuid": cmd.ID}}
			})
			if recovering {
				mark(fingerprint(r), nil)
				r = j.recoverMissing(t.Context(), a, resultOf(c), func(_ context.Context, serial string, cmd Command) Reply {
					return inspectReceipt(specimen(c.ID, false), serial, cmd, *cmd.check)
				}, r)
				if r.Data == nil {
					t.Fatal("fixture did not verify recovery")
				}
			}
			digest := fingerprint(r)
			if mode == "different answer" {
				digest = fingerprint("unrelated")
			} else if mode == "malformed" {
				digest = "bad"
			}
			var marker, ack []byte
			if mode == "nonempty marker" {
				marker = []byte("partial")
			}
			if mode == "nonempty ack" {
				ack = []byte("partial")
			}
			if mode != "missing marker" && mode != "older stop" {
				mark(digest, marker)
			}
			if mode == "mismatched ack" {
				digest = fingerprint("another")
			}
			if mode != "waiting" && mode != "older stop" && mode != "recovered waiting" {
				mark(digest+".ack", ack)
			}
			want := mode == "acknowledged" || mode == "older stop" || mode == "recovered acknowledged"
			if ReadyForReplacement(j.Dir, a) != want {
				t.Fatal("wrong delivery state")
			}
		})
	}
}

// A failed delivery can predate the independently proven recovery. Compare
// with the persisted wire format, independently of the local Reply version.
func TestInstallerChecksRetiredJournalErrorAndCurrentDeliverySeparately(t *testing.T) {
	for _, mode := range []string{"confirmed", "stop confirmed", "current waiting", "unverified", "another code", "other UUID", "orphan ack", "old damaged answer", "conflicting answer"} {
		t.Run(mode, func(t *testing.T) {
			j := Journal{Dir: t.TempDir()}
			a, c := sampleAccess(), sale(t)
			path := filepath.Join(j.Dir, c.ID)
			save := func(suffix string, data []byte) {
				t.Helper()
				if err := persist(path+suffix, data); err != nil {
					t.Fatal(err)
				}
			}
			stop := j.execute(t.Context(), a, c, func(context.Context, string, Command) Reply { return unknown(c.ID) })
			id, code := c.ID, "199"
			if mode == "another code" {
				code = "198"
			} else if mode == "other UUID" {
				id = a.ID
			}
			raw := json.RawMessage(`{"service_journal_error":` + code + `,"service_stop":"unresolved_document","id":"` + id + `"}`)
			older := ".delivery-" + fingerprint(raw)
			if mode != "orphan ack" {
				save(older, nil)
			}
			if mode == "stop confirmed" || mode == "orphan ack" {
				save(older+".ack", nil)
			}
			if mode != "unverified" {
				recovered := j.recoverMissing(t.Context(), a, resultOf(c), func(_ context.Context, serial string, cmd Command) Reply {
					return inspectReceipt(specimen(c.ID, false), serial, cmd, *cmd.check)
				}, stop)
				if recovered.Data == nil {
					t.Fatal("fixture did not verify recovery")
				}
				current := ".delivery-" + fingerprint(recovered)
				save(current, nil)
				if mode != "current waiting" {
					save(current+".ack", nil)
				}
				if mode == "old damaged answer" {
					save(".answer", []byte("{"))
				}
				if mode == "conflicting answer" {
					i, ok := readIntent(path, a.Public+"/"+a.Serial+"/"+a.Device, c.ID)
					if !ok || !i.saveAnswer(path+".answer", Reply{ID: c.ID, Data: object{"uuid": c.ID}}) {
						t.Fatal("fixture")
					}
				}
			}
			want := mode == "confirmed" || mode == "stop confirmed" || mode == "old damaged answer"
			if ReadyForReplacement(j.Dir, a) != want {
				t.Fatal("incorrect delivery status for 199")
			}
		})
	}
}

// The receipt reader owns the exact original-error contract. In builds
// without that contract a second readable answer remains unexplained.
func TestInstallerChecksPairedDriverReply(t *testing.T) {
	_, supported := any(Reply{}).(interface{ invalidSum(string) bool })
	modes := []string{"confirmed", "old delivery pending", "current delivery pending", "invalid proof", "foreign UUID", "other code", "extra field", "unknown marker"}
	if supported {
		// A receipt reader that recognizes 16 must require proof even when
		// the original error has already been accepted by the server.
		modes = append(modes, "proof missing")
	}
	for _, mode := range modes {
		t.Run(mode, func(t *testing.T) {
			a, c, j := sampleAccess(), sale(t), Journal{Dir: t.TempDir()}
			path := filepath.Join(j.Dir, c.ID)
			write := func(ext string, data []byte) {
				t.Helper()
				if err := persist(path+ext, data); err != nil {
					t.Fatal(err)
				}
			}
			task := object{"status": "error", "error": object{"code": 16}}
			data := object{"uuid": c.ID, "results": []object{task}}
			switch mode {
			case "foreign UUID":
				data["uuid"] = a.ID
			case "other code":
				task["error"] = object{"code": 17}
			case "extra field":
				task["result"] = nil
			}
			original := j.execute(t.Context(), a, c, func(context.Context, string, Command) Reply {
				return Reply{ID: c.ID, Data: data}
			})
			marker := ".delivery-" + fingerprint(original)
			write(marker, nil)
			if mode != "old delivery pending" {
				write(marker+".ack", nil)
			}
			if mode != "proof missing" {
				i, ok := readIntent(path, a.Public+"/"+a.Serial+"/"+a.Device, c.ID)
				if !ok {
					t.Fatal("missing intent")
				}
				r := inspectReceipt(specimen(c.ID, false), a.Serial, Command{Action: "recover", Device: c.Device, ID: c.ID, check: &i}, i)
				if !verifiedRecovery(r, a.Serial, i) {
					t.Fatal("missing synthetic proof")
				}
				if mode == "invalid proof" {
					r.Data["uuid"] = a.ID
				}
				if !i.saveAnswer(path+".recovered", r) {
					t.Fatal("save proof")
				}
				current := ".delivery-" + fingerprint(r)
				write(current, nil)
				if mode != "current delivery pending" {
					write(current+".ack", nil)
				}
				if mode == "unknown marker" {
					write(".delivery-"+fingerprint("other"), nil)
				}
			}
			want := supported && (mode == "confirmed" || mode == "old delivery pending")
			if ReadyForReplacement(j.Dir, a) != want {
				t.Fatal("wrong readiness for original error 16")
			}
		})
	}
}
