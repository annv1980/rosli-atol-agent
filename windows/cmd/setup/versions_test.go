package main

import (
	"encoding/binary"
	"os"
	"path/filepath"
	"testing"
)

func seededService(t *testing.T) (string, []byte, []byte) {
	t.Helper()
	return seededVersion(t, "1.0.1")
}
func seededVersion(t *testing.T, version string) (string, []byte, []byte) {
	t.Helper()
	dir := t.TempDir()
	old := []byte("synthetic approved service A")
	latest := []byte("synthetic approved service B")
	if saveFile(dir, serviceFile, old) != nil || saveVersions(dir, installationVersions{Active: identity(version, old)}) != nil {
		t.Fatal("fixture")
	}
	return dir, old, latest
}
func TestPackageIsSeparateFromAOneStepVersionChange(t *testing.T) {
	dir, old, latest := seededService(t)
	if err := os.Mkdir(filepath.Join(dir, "journal"), 0700); err != nil {
		t.Fatal(err)
	}
	uuid := "00000000-0000-4000-8000-000000000081"
	entries := []string{"access.bin", "journal/" + uuid + ".intent", "journal/" + uuid + ".answer", "journal/" + uuid + ".paper", "journal/" + uuid + ".paper.end"}
	originals := map[string]os.FileInfo{}
	for _, name := range entries {
		path := filepath.Join(dir, name)
		if os.WriteFile(path, []byte(name), 0600) != nil {
			t.Fatal("fixture")
		}
		originals[name], _ = os.Stat(path)
	}
	check := func(expected []byte) {
		_, current, err := installed(dir)
		if err != nil || string(current) != string(expected) {
			t.Fatal("wrong installation")
		}
		for _, name := range entries {
			path := filepath.Join(dir, name)
			stat, e := os.Stat(path)
			data, readErr := os.ReadFile(path)
			if e != nil || readErr != nil || !os.SameFile(stat, originals[name]) || string(data) != name {
				t.Fatal("changed access/journal", name)
			}
		}
	}
	upgrade, err := planVersion(dir, "1.0.2", latest)
	if err != nil || upgrade.rollback {
		t.Fatal("missing upgrade")
	}
	check(old)
	if upgrade.apply(dir, latest) != nil {
		t.Fatal("upgrade")
	}
	check(latest)
	if upgrade.apply(dir, latest) == nil {
		t.Fatal("replayed update")
	}
	rollback, err := planVersion(dir, "1.0.2", latest)
	if err != nil || !rollback.rollback {
		t.Fatal("missing rollback")
	}
	if rollback.apply(dir, latest) != nil {
		t.Fatal("rollback")
	}
	check(old)
	if rollback.apply(dir, latest) == nil {
		t.Fatal("replayed rollback")
	}
	if _, err = planVersion(dir, "1.0.1", old); err == nil {
		t.Fatal("offered a second rollback")
	}
}

func TestRefuseUnprovenOrMixedBuilds(t *testing.T) {
	for _, mode := range []string{"unknown", "corrupt", "wrong layout", "incompatible receipt contract", "unsafe downgrade", "another installed file", "same label", "lower package", "bad backup", "changed during confirmation", "wrong candidate"} {
		t.Run(mode, func(t *testing.T) {
			dir, old, latest := seededService(t)
			p, err := planVersion(dir, "1.0.2", latest)
			if err != nil {
				t.Fatal(err)
			}
			version := "1.0.2"
			switch mode {
			case "unknown":
				os.Remove(filepath.Join(dir, versionFile))
			case "corrupt":
				saveFile(dir, versionFile, []byte("partial"))
			case "incompatible receipt contract":
				state := p.before
				state.Active.ReceiptContract = "claim"
				saveVersions(dir, state)
			case "unsafe downgrade":
				if p.apply(dir, latest) != nil {
					t.Fatal("fixture")
				}
				state, _, _ := installed(dir)
				state.Previous.ReceiptContract = "claim"
				saveVersions(dir, state)
			case "wrong layout":
				state := p.before
				state.Active.Layout = "legacy"
				saveVersions(dir, state)
			case "another installed file":
				saveFile(dir, serviceFile, []byte("foreign"))
			case "same label":
				version = "1.0.1"
			case "lower package":
				version = "1.0.0"
			case "bad backup":
				if p.apply(dir, latest) != nil {
					t.Fatal("fixture")
				}
				saveFile(dir, previousFile, []byte("foreign"))
			case "changed during confirmation":
				saveFile(dir, serviceFile, []byte("new installation"))
				if p.apply(dir, latest) == nil {
					t.Fatal("stale plan")
				}
				return
			case "wrong candidate":
				if p.apply(dir, old) == nil {
					t.Fatal("wrong candidate")
				}
				return
			}
			if _, err := planVersion(dir, version, latest); err != incompatibleVersion {
				t.Fatal("accepted", mode)
			}
		})
	}
}
func TestChecksTheBaseOfThePersonalizedPackage(t *testing.T) {
	dir := t.TempDir()
	base := []byte("synthetic approved package")
	pin := identity("1.0.1", base).SHA256
	copyWithPayload := append(append([]byte{}, base...), []byte("fixture")...)
	copyWithPayload = binary.LittleEndian.AppendUint32(copyWithPayload, 7)
	copyWithPayload = append(copyWithPayload, []byte("TEST")...)
	path := filepath.Join(dir, "package")
	if os.WriteFile(path, copyWithPayload, 0600) != nil || !matchesPackage(path, "TEST", pin) {
		t.Fatal("personalized digest")
	}
	copyWithPayload[0]++
	if os.WriteFile(path, copyWithPayload, 0600) != nil || matchesPackage(path, "TEST", pin) {
		t.Fatal("accepted different file")
	}
}

func TestOriginalIsNeverOverwrittenWithoutAPreviousCopy(t *testing.T) {
	dir, old, next := seededService(t)
	plan, e := planVersion(dir, "1.0.2", next)
	if e != nil {
		t.Fatal(e)
	}
	if os.Mkdir(filepath.Join(dir, previousFile), 0700) != nil {
		t.Fatal("fixture")
	}
	if err := plan.apply(dir, next); err != changeUnknown {
		t.Fatal("ignored backup error")
	}
	state, actual, err := installed(dir)
	if err != nil || state != plan.before || string(actual) != string(old) {
		t.Fatal("changed original")
	}
}
