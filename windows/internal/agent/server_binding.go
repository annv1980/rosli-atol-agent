package agent

import (
	"bytes"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
)

// Keep access.bin intact across an explicitly approved version change.
// The protected service token authenticates a destination in the adjacent
// version record. Neither the token nor a configurable URL is in this record.
func serverProof(a Access, name string) string {
	mac := hmac.New(sha256.New, []byte(a.Token))
	mac.Write([]byte("example-service-v1\n" + a.Public + "\n" + name))
	return hex.EncodeToString(mac.Sum(nil))
}

func ServerProof(a Access) string { return serverProof(a, Environment()) }

func LoadEnvironment(dir string, a Access) bool { return server.restore(dir, a) }

func (b *binding) restore(dir string, a Access) bool {
	var state struct {
		Active      struct{ Version, SHA256 string }
		ServerProof string
	}
	raw, err := os.ReadFile(filepath.Join(dir, "RosliAtolExample.version"))
	if err != nil || len(raw) > 2048 || json.Unmarshal(raw, &state) != nil || !a.Valid() {
		return false
	}
	if state.ServerProof == "" {
		// Setup only. An unbound worker never guesses from a previous file.
		return matchesLegacy(filepath.Join(dir, "RosliAtolExample.exe"), b.current(), state.Active.Version, state.Active.SHA256)
	}
	for _, name := range []string{"staging", "production", "local"} {
		if hmac.Equal([]byte(state.ServerProof), []byte(serverProof(a, name))) {
			return b.selectEnvironment(name)
		}
	}
	return false
}

// Verify an older fixed-origin executable before allowing it to keep a binding.
// Only a matching, stamped installation can be changed or returned to.
func MatchesPrevious(path, version, digest string) bool {
	return matchesLegacy(path, Environment(), version, digest)
}

func matchesLegacy(path, name, version, digest string) bool {
	if (name != "production" && name != "local") || (version != "1.0.0" && version != "1.0.1" && version != "1.0.2") {
		return false
	}
	info, err := os.Lstat(path)
	if err != nil || !info.Mode().IsRegular() || info.Size() > 64<<20 {
		return false
	}
	image, err := os.ReadFile(path)
	if err != nil || fmt.Sprintf("%x", sha256.Sum256(image)) != digest {
		return false
	}
	// Only the matching example origin is accepted. No private binary exceptions.
	return bytes.Count(image, []byte("/integrations/atol/")) == 1 && bytes.Contains(image, []byte(endpoint(name)))
}
