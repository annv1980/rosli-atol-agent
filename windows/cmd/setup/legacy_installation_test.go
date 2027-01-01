package main

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/annv1980/rosli-atol-agent/windows/internal/agent"
)

// The initial 1.0.0 release wrote a binding-only intent and a checksummed
// answer without Digest. It did not create RosliAtolExample.version.
const legacyUUID = "41414141-2222-4222-9222-555555555555"

func legacyFiles(t *testing.T, dir string, a agent.Access, complete bool) map[string]string {
	t.Helper()
	binding := a.Public + "/" + a.Serial + "/" + a.Device
	journal := filepath.Join(dir, "journal")
	if err := os.Mkdir(journal, 0700); err != nil {
		t.Fatal(err)
	}
	base := filepath.Join(journal, legacyUUID)
	files := map[string]string{filepath.Join(dir, "access.bin"): "synthetic protected access", base + ".intent": binding}
	if complete {
		record := struct {
			Binding  string
			Reply    agent.Reply
			Checksum string
		}{binding, agent.Reply{ID: legacyUUID, Data: map[string]any{"uuid": legacyUUID}}, ""}
		raw, err := json.Marshal(record)
		if err != nil {
			t.Fatal(err)
		}
		record.Checksum = fmt.Sprintf("%x", sha256.Sum256(raw))
		raw, err = json.Marshal(record)
		if err != nil {
			t.Fatal(err)
		}
		files[base+".answer"] = string(raw)
	}
	for path, data := range files {
		if err := os.WriteFile(path, []byte(data), 0600); err != nil {
			t.Fatal(err)
		}
	}
	if agent.ReadyForReplacement(journal, a) != complete {
		t.Fatal("incorrect legacy journal assessment")
	}
	return files
}

func replacementAccess() (agent.Access, agent.SetupTarget) {
	a := agent.Access{ID: grantID, Secret: grantSecret, Token: strings.Repeat("b", 64), Serial: serialNumber, Device: "rosli", Public: grantID}
	busy := false
	return a, agent.SetupTarget{Target: agent.Target{Restore: true, Serial: a.Serial, Device: a.Device, Public: a.Public}, ChangeVersion: true, WorkPending: &busy, ReceiptContract: agent.ReceiptContract}
}

func preserveFiles(t *testing.T, files map[string]string) func() {
	t.Helper()
	originals := make(map[string]os.FileInfo)
	for path := range files {
		info, err := os.Stat(path)
		if err != nil {
			t.Fatal(err)
		}
		originals[path] = info
	}
	return func() {
		t.Helper()
		for path, want := range files {
			data, err := os.ReadFile(path)
			info, statErr := os.Stat(path)
			if err != nil || statErr != nil || string(data) != want || !os.SameFile(info, originals[path]) {
				t.Fatal("changed original", filepath.Base(path))
			}
		}
	}
}

func TestLegacyInstallationWithoutVersionFileIsNotAReplacementCandidate(t *testing.T) {
	for _, tc := range []struct {
		name, version string
		pid           uint32
		complete      bool
	}{
		{"same label", "1.0.0", 71, true},
		{"later package", "1.0.2", 71, true},
		{"stopped", "1.0.2", 0, true},
		{"intent only", "1.0.2", 0, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			dir := t.TempDir()
			a, target := replacementAccess()
			files := legacyFiles(t, dir, a, tc.complete)
			const original = "synthetic unmarked 1.0.0"
			if err := saveFile(dir, serviceFile, []byte(original)); err != nil {
				t.Fatal(err)
			}
			files[filepath.Join(dir, serviceFile)] = original
			unchanged := preserveFiles(t, files)
			v := versionChange{
				dir: dir, image: []byte("synthetic alternative"), version: tc.version,
				current:    func() (serviceInstance, error) { return serviceInstance{a, tc.pid}, nil },
				ready:      func(a agent.Access) bool { return agent.ReadyForReplacement(filepath.Join(dir, "journal"), a) },
				confirm:    func(string, versionPlan) bool { t.Fatal("prompted for unproven replacement"); return false },
				authorize:  func(context.Context, string, string, agent.Access) bool { t.Fatal("consumed grant"); return false },
				finishIdle: func(uint32, func() bool) bool { t.Fatal("stopped the service"); return false },
				start:      func() error { t.Fatal("started the service"); return nil },
			}
			if version, err := v.run(t.Context(), grantID, grantSecret, target); err != incompatibleVersion || version != "" {
				t.Fatal("unmarked installation accepted", err, version)
			}
			for _, name := range []string{versionFile, previousFile} {
				if _, err := os.Lstat(filepath.Join(dir, name)); !os.IsNotExist(err) {
					t.Fatal("invented installation history", name)
				}
			}
			unchanged()
		})
	}
}

// A distinct fixture with two declared, compatible builds. No version file
// is inferred or added to the unmarked installation exercised above.
func TestStampedPairPreservesBindingAndLegacyReceiptAcrossBothDirections(t *testing.T) {
	for _, previous := range []string{"1.0.0", "1.0.1", "1.0.2"} {
		for _, mode := range []string{"stopped", "running", "pending on return"} {
			t.Run(previous+"/"+mode, func(t *testing.T) {
				checkStampedReplacement(t, previous, mode)
			})
		}
	}
}

func checkStampedReplacement(t *testing.T, previous, mode string) {
	t.Helper()
	running := mode != "stopped"
	dir, old, next := seededVersion(t, previous)
	a, target := replacementAccess()
	unchanged := preserveFiles(t, legacyFiles(t, dir, a, true))
	journal := filepath.Join(dir, "journal")
	pid := uint32(0)
	if running {
		pid = 71
	}
	confirms, permits, exits, starts := 0, 0, 0, 0
	v := versionChange{
		dir: dir, image: next, version: agent.Version,
		current: func() (serviceInstance, error) { return serviceInstance{a, pid}, nil },
		ready:   func(saved agent.Access) bool { return agent.ReadyForReplacement(journal, saved) },
		confirm: func(serial string, p versionPlan) bool {
			if serial != a.Serial || p.rollback != (confirms == 1) {
				t.Fatal("wrong confirmation")
			}
			confirms++
			return true
		},
		authorize: func(_ context.Context, id, secret string, saved agent.Access) bool {
			permits++
			return id == grantID && secret == grantSecret && saved == a
		},
		finishIdle: func(p uint32, allow func() bool) bool {
			if p == 0 || p != pid || !allow() {
				t.Fatal("wrong worker")
			}
			exits++
			pid = 0
			return true
		},
		start: func() error {
			if pid != 0 {
				t.Fatal("second executor")
			}
			starts++
			pid = uint32(71 + starts)
			return nil
		},
	}
	apply := func(want string, image []byte) {
		t.Helper()
		version, err := v.run(t.Context(), grantID, grantSecret, target)
		state, actual, readErr := installed(dir)
		if err != nil || readErr != nil || version != want || state.Active != identity(want, image) || string(actual) != string(image) {
			t.Fatal("unconfirmed change", version, err, readErr)
		}
		if (pid != 0) != running || !v.ready(a) {
			t.Fatal("wrong process state or unreadable receipt")
		}
		unchanged()
	}
	apply(agent.Version, next)
	// An additional unfinished receipt must prevent a return even with an intact backup.
	if mode == "pending on return" {
		pending := filepath.Join(journal, "33333333-2222-4222-9222-555555555555.intent")
		if err := os.WriteFile(pending, []byte(a.Public+"/"+a.Serial+"/"+a.Device), 0600); err != nil {
			t.Fatal(err)
		}
		if version, err := v.run(t.Context(), grantID, grantSecret, target); err != changeBusy || version != "" || permits != 1 || confirms != 1 {
			t.Fatal("unfinished operation allowed a return")
		}
		if _, err := os.Stat(pending); err != nil || exits != 1 || starts != 1 {
			t.Fatal("lost intent or restarted")
		}
		unchanged()
		return
	}
	apply(previous, old)
	if _, err := planVersion(dir, previous, old); err != incompatibleVersion {
		t.Fatal("offered a second rollback")
	}
	if confirms != 2 || permits != 2 || starts != exits || running && starts != 2 || !running && starts != 0 {
		t.Fatal("unexpected actions", confirms, permits, exits, starts)
	}
}
