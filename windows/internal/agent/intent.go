package agent

import (
	"crypto/sha256"
	"encoding/json"
	"fmt"
)

// Only fingerprints go to disk. The first is for exact redelivery, the
// second for checking the numbered FN receipt without the sales payload.
type intent struct {
	Binding, ID, Digest, Receipt, Checksum string
}

func fingerprint(v any) string {
	data, err := json.Marshal(v)
	if err != nil {
		return ""
	}
	return fmt.Sprintf("%x", sha256.Sum256(data))
}

func newIntent(binding string, c Command) intent {
	c.Expires = nil
	i := intent{Binding: binding, ID: c.ID, Digest: fingerprint(c)}
	doc := c.Request.Tasks[0]
	if doc["type"] == "sell" || doc["type"] == "sellReturn" {
		i.Receipt = fingerprint([]any{c.ID, c.Guard, doc["type"], doc["total"]})
	}
	i.Checksum = fingerprint(i)
	return i
}

func readIntent(path, binding, id string) (intent, bool) {
	var i intent
	raw, err := readRecord(path + ".intent")
	if err != nil || decode(raw, &i) != nil || i.Binding != binding || i.ID != id || !key.MatchString(i.Digest) {
		return intent{}, false
	}
	checksum := i.Checksum
	i.Checksum = ""
	if checksum != fingerprint(i) {
		return intent{}, false
	}
	i.Checksum = checksum
	return i, true
}

func (i intent) unresolved() Reply {
	if i.Receipt != "" {
		return Reply{ID: i.ID, Stop: "unresolved_document"}
	}
	return unknown(i.ID)
}
