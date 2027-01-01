package agent

import (
	"bytes"
	"encoding/hex"
	"reflect"
	"strings"
)

type journalEntry struct {
	Code int
	FD   int
	Date string
}

// The two documented search inputs are a braced GUID and 16 bytes.
// Our independent binary search key is the application's UUID (RFC 9562).
// The driver must confirm both inputs and the reverse lookup for this FD.
// Never infer the driver's byte order or try alternative permutations.
func locateReceipt(d receiptReader, id string) (journalEntry, bool) {
	key, err := hex.DecodeString(strings.ReplaceAll(id, "-", ""))
	if err != nil || len(key) != 16 || bytes.Equal(key, make([]byte, 16)) {
		return journalEntry{}, false
	}
	fd, echo, code := d.byGUID(id)
	if code != 0 || fd <= 0 {
		return journalEntry{Code: code}, false
	}
	reverse, when, code := d.byNumber(fd)
	if code != 0 || !bytes.Equal(echo, reverse) {
		return journalEntry{Code: code}, false
	}
	binary, confirmed, code := d.byGUIDBytes(bytes.Clone(key))
	return journalEntry{code, fd, when}, code == 0 && binary == fd && bytes.Equal(confirmed, key) && bytes.Equal(reverse, confirmed)
}

// The journal has TLVs only for the latest FD. On journal error 199
// rely on the numbered FN document only with all UUID and date checks.
// A contradiction or an incomplete successful reply is never an outage.
func (entry journalEntry) matchesArchive(d receiptReader, head int, p proof, fn object, lookupOnly bool) (bool, int) {
	if entry.FD < head {
		return entry.Date == p.Date, 0
	}
	ej, code := d.journal()
	if code == journalError {
		return lookupOnly && entry.Date == p.Date, code
	}
	return code == 0 && reflect.DeepEqual(fn, ej), code
}
