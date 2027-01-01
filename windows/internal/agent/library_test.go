package agent

import (
	"errors"
	"os"
	"path/filepath"
	"testing"
)

func TestDriverFileMustMatch(t *testing.T) {
	path := DriverPath(t.TempDir())
	if err := VerifyDriver(path); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("expected missing DLL: %v", err)
	}
	if err := os.MkdirAll(filepath.Dir(path), 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte("not the verified driver"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := VerifyDriver(path); err == nil || errors.Is(err, os.ErrNotExist) {
		t.Fatalf("expected mismatch: %v", err)
	}
}
