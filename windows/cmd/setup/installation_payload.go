package main

import (
	"bytes"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"os"
	"regexp"
)

const installationTrailer = "EXAMPLE_ATOL_SETUP_V2\n"

type installationPayload struct {
	ID, Secret, Environment string
}

type handoff struct {
	ID          string `json:"id"`
	Environment string `json:"environment"`
	Seed        string `json:"seed"`
	Proof       string `json:"proof"`
}

var installationID = regexp.MustCompile("^[a-f0-9]{8}-[a-f0-9]{4}-[a-f0-9]{4}-[a-f0-9]{4}-[a-f0-9]{12}$")
var badPayload = errors.New("Не удалось прочитать параметры установки. Скачайте установщик заново из Росли.")

func readInstallationPayload(path string) (installationPayload, error) {
	file, err := os.Open(path)
	if err != nil {
		return installationPayload{}, badPayload
	}
	defer file.Close()
	base, length, ok := payloadBounds(file, installationTrailer)
	if !ok {
		return installationPayload{}, badPayload
	}
	var h handoff
	raw, err := io.ReadAll(io.NewSectionReader(file, base, length))
	if err != nil || int64(len(raw)) != length {
		return installationPayload{}, badPayload
	}
	d := json.NewDecoder(bytes.NewReader(raw))
	d.DisallowUnknownFields()
	if d.Decode(&h) != nil || d.Decode(new(any)) != io.EOF || !installationID.MatchString(h.ID) {
		return installationPayload{}, badPayload
	}
	// Require the canonical PHP envelope so duplicate fields and aliases
	// cannot give another reader a different interpretation of the server.
	canonical, err := json.Marshal(h)
	if err != nil || !bytes.Equal(canonical, raw) {
		return installationPayload{}, badPayload
	}
	seed, err := hex.DecodeString(h.Seed)
	if err != nil || len(seed) != 32 {
		return installationPayload{}, badPayload
	}
	// The seed never crosses the network. A different environment or UUID
	// yields a different credential, even if the check value is replaced.
	mac := hmac.New(sha256.New, seed)
	mac.Write([]byte("example-atol-v2\n" + h.Environment + "\n" + h.ID))
	secret := hex.EncodeToString(mac.Sum(nil))
	proof := sha256.Sum256([]byte(secret))
	if !hmac.Equal([]byte(h.Proof), []byte(hex.EncodeToString(proof[:]))) {
		return installationPayload{}, badPayload
	}
	return installationPayload{h.ID, secret, h.Environment}, nil
}
