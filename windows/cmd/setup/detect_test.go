package main

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/annv1980/rosli-atol-agent/windows/internal/agent"
)

const oldID = "eeeeeeee-2222-4333-8444-555555555555"

type serialCloud struct {
	*setupFixture
	current  agent.Access
	saved    agent.Access
	attempts int
}

func (f *serialCloud) ReadSetup(context.Context, string, string) (agent.SetupTarget, bool) {
	return agent.SetupTarget{Target: f.target, Automatic: true, Detect: true}, true
}

func (f *serialCloud) IdentifySetup(_ context.Context, id, secret, serial string, known, previous agent.Access) (agent.SetupTarget, bool) {
	f.attempts++
	if previous != f.current || serial != serialNumber || id != grantID || secret != grantSecret {
		f.Fatal("lost identity or grant")
	}
	chosen := agent.SetupTarget{Target: f.target, Automatic: true, Detect: true}
	chosen.Serial = serial
	if previous.Valid() && previous.Serial != serial {
		chosen.PreviousPrints = &[]string{}
		if known != f.saved {
			f.Fatal("incorrect saved enrollment")
		}
	}
	if known.Valid() {
		chosen.Public, chosen.Installed = known.Public, true
	}
	if f.scenario == "different-reply" {
		chosen.Serial = "123"
	}
	return chosen, f.scenario != "revoked" || f.attempts < 2
}

func (f *serialCloud) Bound(_ context.Context, a agent.Access) bool {
	f.trace = append(f.trace, "bound")
	if a.Serial != serialNumber || !a.Valid() {
		f.Fatal("bad access")
	}
	return true
}
func (f *serialCloud) CheckPOS(_ context.Context, a agent.Access, resume bool) (bool, bool, time.Duration) {
	if resume != (f.current.Serial == serialNumber || f.saved.Valid()) || a.ID != grantID {
		f.Fatal("wrong confirmation")
	}
	f.trace = append(f.trace, "pos")
	return true, false, 0
}

func TestSingleStoreDownload(t *testing.T) {
	saved := agent.Access{Public: oldID, Serial: serialNumber, Device: "rosli", ID: oldID, Secret: strings.Repeat("a", 64), Token: strings.Repeat("b", 64)}
	for _, name := range []string{"new", "same", "swapped", "returned", "ambiguous", "device_busy", "different-reply", "revoked"} {
		t.Run(name, func(t *testing.T) {
			f := &serialCloud{setupFixture: &setupFixture{T: t, scenario: name, target: agent.Target{Public: grantID, Device: "rosli"}}}
			switch name {
			case "same", "different-reply":
				f.current = saved
			case "swapped", "returned", "revoked":
				f.current = saved
				f.current.Serial = "000999"
				if name == "returned" {
					f.saved = saved
					f.saved.Public = "77777777-2222-4333-8444-555555555555"
				}
			}
			flow := f.flow()
			flow.cloud = f
			flow.prepareDriver = func(bool) error { return nil }
			flow.installedAccess = func(agent.SetupTarget) (agent.Access, error) { return f.current, nil }
			switched := false
			flow.devices = deviceSlots{
				read: func(context.Context, agent.Access) (string, string) {
					if name == "device_busy" {
						return "", "device_busy"
					}
					if name == "ambiguous" {
						return "", "usb_ambiguous"
					}
					return serialNumber, ""
				},
				saved: func(string) (agent.Access, error) { return f.saved, nil },
				change: func(_ context.Context, old, next agent.Access, returning bool, prints []string, allow func() bool) error {
					if old != f.current || next.Serial != serialNumber || returning != (name == "returned") {
						t.Fatal("wrong change")
					}
					if !allow() {
						return changeBusy
					}
					switched = true
					return nil
				},
			}
			err := flow.run(t.Context(), grantID, grantSecret)
			if name == "device_busy" && (err != notIdle || f.attempts != 0) {
				t.Fatal("busy worker selected a register")
			}
			failure := name == "device_busy" || name == "revoked" || name == "ambiguous" || name == "different-reply"
			trace := strings.Join(f.trace, " ")
			if (err != nil) != failure || switched != (name == "swapped" || name == "returned") || strings.Contains(trace, "pos") == failure || slices.Contains(f.trace, "install") != (name == "new") {
				t.Fatalf("switch=%t, trace=%s, err=%v", switched, trace, err)
			}
		})
	}
}

func TestSwitchLeavesWholeJournalAndRecoversFromRenameFailure(t *testing.T) {
	for _, fail := range []bool{false, true} {
		dir := t.TempDir()
		active := filepath.Join(dir, "RosliAtolExample")
		next, _ := deviceDirectory(active, "002")
		parked, _ := deviceDirectory(active, "001")
		for path, data := range map[string]string{active: "A", next: "B"} {
			if os.MkdirAll(filepath.Join(path, "journal"), 0700) != nil || os.WriteFile(filepath.Join(path, "journal", "proof"), []byte(data), 0600) != nil {
				t.Fatal("fixture")
			}
		}
		if err := exchangeDirectories(active, parked, next, func(a, b string) error {
			if fail && a == next {
				return errors.New("locked")
			}
			return os.Rename(a, b)
		}); (err != nil) != fail {
			t.Fatal(err)
		}
		from, to := parked, active
		if fail {
			from, to = active, next
		}
		for path, want := range map[string]string{from: "A", to: "B"} {
			data, err := os.ReadFile(filepath.Join(path, "journal", "proof"))
			if err != nil || string(data) != want {
				t.Fatal("lost journal")
			}
		}
	}
	if _, err := deviceDirectory("dir", "../escape"); err == nil {
		t.Fatal("invalid number")
	}
}
