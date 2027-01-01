package main

import (
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestPrepareSetupSkipsNetworkForVerifiedLocalPackage(t *testing.T) {
	dir := t.TempDir()
	const name = "KKT10-10.10.9.0-windows64-setup.exe"
	source := writeSetup(t, dir, name, "official")
	target := filepath.Join(t.TempDir(), "setup.exe")
	err := prepareSetup(target, []string{dir}, checksum("official"), func(string) error {
		t.Fatal("unexpected network")
		return nil
	}, func([]string) (string, error) {
		t.Fatal("unexpected browser")
		return "", nil
	})
	if err != nil || !hasHash(target, checksum("official")) || !hasHash(source, checksum("official")) {
		t.Fatalf("verified local file not reused safely: %v", err)
	}
}

func TestPrepareSetupSkipsCorruptCacheAndDiscardsPartialDownload(t *testing.T) {
	for _, browser := range []bool{false, true} {
		dir := t.TempDir()
		writeSetup(t, dir, "KKT10-10.10.9.0-windows64-setup.exe", "wrong")
		target := filepath.Join(t.TempDir(), "setup.exe")
		err := prepareSetup(target, []string{dir}, checksum("official"), func(path string) error {
			if browser {
				writeSetup(t, filepath.Dir(path), filepath.Base(path), "incomplete")
				return errors.New("interrupted")
			}
			return os.WriteFile(path, []byte("official"), 0600)
		}, func(dirs []string) (string, error) {
			if !browser || dirs[0] != dir {
				t.Fatal("unexpected fallback")
			}
			if _, err := os.Stat(target); !os.IsNotExist(err) {
				t.Fatal("partial download not removed")
			}
			return writeSetup(t, dir, "KKT10-10.10.9.0-windows64-setup (1).exe", "official"), nil
		})
		if err != nil || !hasHash(target, checksum("official")) {
			t.Fatalf("fallback failed: browser=%t err=%v", browser, err)
		}
	}
}

func writeSetup(t *testing.T, dir, name, data string) string {
	t.Helper()
	path := filepath.Join(dir, name)
	if err := os.WriteFile(path, []byte(data), 0600); err != nil {
		t.Fatal(err)
	}
	return path
}

func checksum(data string) string {
	digest := sha256.Sum256([]byte(data))
	return hex.EncodeToString(digest[:])
}

func TestBrowserAdvancesOnlyForVerifiedFile(t *testing.T) {
	for _, data := range []string{"wrong", "verified"} {
		t.Run(data, func(t *testing.T) {
			dir := t.TempDir()
			file := writeSetup(t, dir, "KKT10-10.10.9.0-windows64-setup.exe", data)
			ready := 0
			path, err := waitForBrowserSetup([]string{dir}, checksum("verified"), func() { ready++ })
			if data == "verified" {
				if err != nil || path != file || ready != 1 {
					t.Fatal("missing verification step", err, ready)
				}
			} else if err == nil || path != "" || ready != 0 {
				t.Fatal("advanced after failed browser download", err, ready)
			}
		})
	}
}

func TestBrowserDownloadIsDetectedAfterCompletion(t *testing.T) {
	dir := t.TempDir()
	partial := writeSetup(t, dir, "KKT10-10.10.9.0-windows64-setup.exe.crdownload", "verified installer")
	if path, err := findDownloadedSetup([]string{dir}, checksum("verified installer")); path != "" || err != nil {
		t.Fatalf("partial download accepted: %s %v", path, err)
	}
	complete := strings.TrimSuffix(partial, ".crdownload")
	if err := os.Rename(partial, complete); err != nil {
		t.Fatal(err)
	}
	if path, err := findDownloadedSetup([]string{dir}, checksum("verified installer")); path != complete || err != nil {
		t.Fatalf("completed file not detected: %s %v", path, err)
	}
}

func TestBrowserDuplicateAndRedirectedFolder(t *testing.T) {
	empty, redirected := t.TempDir(), t.TempDir()
	expected := writeSetup(t, redirected, "KKT10-10.10.9.0-windows64-setup (2).EXE", "verified installer")
	if path, err := findDownloadedSetup([]string{empty, redirected}, checksum("verified installer")); path != expected || err != nil {
		t.Fatalf("duplicate in custom folder not detected: %s %v", path, err)
	}
}

func TestOldArchiveIsNeverUsedAsWindowsInstaller(t *testing.T) {
	dir := t.TempDir()
	writeSetup(t, dir, "10.10.7.0.zip", "old archive")
	writeSetup(t, dir, "KKT10-10.10.7.0-windows64-setup.exe", "old installer")
	if path, err := findDownloadedSetup([]string{dir}, checksum("old installer")); path != "" || err != nil {
		t.Fatalf("wrong version accepted: %s %v", path, err)
	}
}

func TestRenamingWrongVersionCannotBypassHashCheck(t *testing.T) {
	dir := t.TempDir()
	writeSetup(t, dir, "KKT10-10.10.9.0-windows64-setup.exe", "old or corrupted installer")
	if path, err := findDownloadedSetup([]string{dir}, checksum("verified installer")); path != "" || err == nil {
		t.Fatalf("invalid installer did not produce an error: %s %v", path, err)
	}
}

func TestValidDuplicateWinsOverAnInvalidOlderDownload(t *testing.T) {
	dir := t.TempDir()
	writeSetup(t, dir, "KKT10-10.10.9.0-windows64-setup (1).exe", "corrupted")
	expected := writeSetup(t, dir, "KKT10-10.10.9.0-windows64-setup.exe", "verified installer")
	if path, err := findDownloadedSetup([]string{dir}, checksum("verified installer")); path != expected || err != nil {
		t.Fatalf("valid download ignored: %s %v", path, err)
	}
}

func TestPrivateCopyIsValidatedBeforeExecution(t *testing.T) {
	dir := t.TempDir()
	source := writeSetup(t, dir, "download.exe", "verified installer")
	target := filepath.Join(dir, "private.exe")
	if err := copyVerifiedSetup(source, target, checksum("verified installer")); err != nil {
		t.Fatal(err)
	}
	if !hasHash(target, checksum("verified installer")) {
		t.Fatal("private copy changed")
	}
	writeSetup(t, dir, "download.exe", "changed after detection")
	if err := copyVerifiedSetup(source, filepath.Join(dir, "tampered.exe"), checksum("verified installer")); err == nil {
		t.Fatal("changed download accepted")
	}
}
