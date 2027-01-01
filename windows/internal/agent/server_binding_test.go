package agent

import (
	"crypto/sha256"
	"fmt"
	"os"
	"path/filepath"
	"testing"
)

func TestRestartAndDifferentEnvironment(t *testing.T) {
	a, dir := sampleAccess(), t.TempDir()
	save := func(data string) {
		if os.WriteFile(filepath.Join(dir, "RosliAtolExample.version"), []byte(data), 0600) != nil {
			t.Fatal("manifest")
		}
	}
	save(fmt.Sprintf(`{"ServerProof":"%s"}`, serverProof(a, "staging")))
	for range 2 {
		var worker binding
		if !worker.restore(dir, a) || worker.current() != "staging" || worker.selectEnvironment("production") {
			t.Fatal("did not preserve staging")
		}
	}
	var setup binding
	setup.selectEnvironment("production")
	if setup.restore(dir, a) {
		t.Fatal("accepted foreign service")
	}
	var worker binding
	changed := a
	changed.Token = fmt.Sprintf("%064x", 97)
	if worker.restore(dir, changed) {
		t.Fatal("accepted another token")
	}
	for _, data := range []string{"{}", "{", `{"ServerProof":"staging"}`} {
		save(data)
		if worker.restore(dir, a) || worker.current() != "" {
			t.Fatal("guessed a destination")
		}
	}
	old := []byte("MZ" + endpoint("production"))
	if os.WriteFile(filepath.Join(dir, "RosliAtolExample.exe"), old, 0600) != nil {
		t.Fatal("fixture")
	}
	save(fmt.Sprintf(`{"Active":{"Version":"1.0.2","SHA256":"%x"}}`, sha256.Sum256(old)))
	if worker.restore(dir, a) || !setup.restore(dir, a) || !worker.selectEnvironment("staging") || worker.restore(dir, a) {
		t.Fatal("old single-origin image used on another server")
	}
}

func TestRollbackCannotRetargetService(t *testing.T) {
	path := filepath.Join(t.TempDir(), "RosliAtolExample.previous")
	for _, name := range []string{"production", "local", "staging"} {
		image := []byte("MZ" + endpoint(name))
		if err := os.WriteFile(path, image, 0600); err != nil {
			t.Fatal(err)
		}
		hash := fmt.Sprintf("%x", sha256.Sum256(image))
		if MatchesPrevious(path, "1.0.2", hash) != (name == "production") ||
			matchesLegacy(path, "staging", "1.0.2", hash) || MatchesPrevious(path, "1.0.2", "wrong") {
			t.Fatal("foreign or unchecked old service", name)
		}
	}
}
