package agent

import (
	"crypto/sha256"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
)

// Setup and every USB worker check the same x64 library from the SDK release.
// A missing file can be installed. An unreadable or different file cannot.
func DriverPath(programFiles string) string {
	return filepath.Join(programFiles, "ATOL", "Drivers10", "KKT", "bin", "fptr10.dll")
}

func VerifyDriver(path string) error {
	const driverHash = "00420d5ecc3c4a1a96196c08bac8ebe3c509356071adefd8673c42f0627a0795"
	f, err := os.Open(path)
	if err != nil {
		return err
	}
	defer f.Close()
	h := sha256.New()
	if _, err := io.Copy(h, f); err != nil {
		return err
	}
	if fmt.Sprintf("%x", h.Sum(nil)) != driverHash {
		return errors.New("ATOL driver mismatch")
	}
	return nil
}
