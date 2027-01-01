package main

import (
	"crypto/hmac"
	"crypto/sha256"
	"encoding/binary"
	"encoding/hex"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/annv1980/rosli-atol-agent/windows/internal/agent"
)

// Both credential routes run against a simulated, offline destination.
func init() { agent.SelectEnvironment("staging") }

func TestHandoffIsBoundToEnvironmentAndInstallation(t *testing.T) {
	const id = "a0000000-0000-4000-8000-000000000001"
	seed := strings.Repeat("B", 32)
	mac := hmac.New(sha256.New, []byte(seed))
	mac.Write([]byte("example-atol-v2\nstaging\n" + id))
	want := hex.EncodeToString(mac.Sum(nil))
	payload := fmt.Sprintf(`{"id":"%s","environment":"staging","seed":"%x","proof":"%x"}`, id, seed, sha256.Sum256([]byte(want)))
	save := func(data, trailer string) (installationPayload, error) {
		raw := binary.LittleEndian.AppendUint32([]byte("MZ"+data), uint32(len(data)))
		path := filepath.Join(t.TempDir(), "ordinary.exe")
		if err := os.WriteFile(path, append(raw, trailer...), 0600); err != nil {
			t.Fatal(err)
		}
		return readInstallationPayload(path)
	}
	p, err := save(payload, installationTrailer)
	if err != nil || p.Environment != "staging" || p.ID != id || p.Secret != want {
		t.Fatal("example handoff mismatch")
	}
	for _, data := range []string{
		"", payload + "{}", strings.Repeat("x", 1025), strings.Replace(payload, "staging", "production", 1),
		strings.Replace(payload, "staging", "local", 1), strings.Replace(payload, "a0000", "b0000", 1),
		strings.Replace(payload, "4242", "aaaa", 1), strings.Replace(payload, "proof", "secret", 1),
		strings.Replace(payload, "{", `{"environment":"production",`, 1),
		strings.Replace(payload, "}", `,"url":"https://example.test/"}`, 1),
	} {
		if _, err := save(data, installationTrailer); err == nil {
			t.Fatal("accepted altered trailer")
		}
	}
	if _, err := save(payload, "EXAMPLE_ATOL_SETUP_V1\n"); err == nil {
		t.Fatal("accepted legacy envelope")
	}
}
