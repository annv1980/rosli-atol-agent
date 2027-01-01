package agent

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
)

// Read-only check for the installer, independent of the server's queue.
// Never request a result, resolve a receipt or touch an existing entry.
func ReadyForReplacement(dir string, a Access) bool {
	_, ok := installerJournal(dir, a, false, nil)
	return ok
}

// RestartReceipt accepts one unresolved original only if the server
// independently names this same UUID after an acknowledged stop.
func RestartReceipt(dir string, a Access) (string, bool) {
	return installerJournal(dir, a, true, nil)
}

// Switching devices preserves the complete journal. Only non-fiscal test
// intents already identified by the server can lack a final answer.
func ReadyForSwitch(dir string, a Access, prints []string) bool {
	_, ok := installerJournal(dir, a, false, prints)
	return ok
}

func installerJournal(dir string, a Access, restart bool, prints []string) (string, bool) {
	stat, err := os.Lstat(dir)
	if !a.Valid() || err != nil || !stat.IsDir() {
		return "", false
	}
	entries, err := os.ReadDir(dir)
	if err != nil {
		return "", false
	}
	files := make(map[string]installerRecords)
	for _, entry := range entries {
		id, ext, ok := strings.Cut(entry.Name(), ".")
		if !ok || !uuid.MatchString(id) || !entry.Type().IsRegular() {
			return "", false
		}
		switch ext {
		case "intent", "answer", "recovered", "paper", "paper.end", "continue":
		default:
			hash, isDelivery := strings.CutPrefix(strings.TrimSuffix(ext, ".ack"), "delivery-")
			info, err := entry.Info()
			if !isDelivery || !key.MatchString(hash) || err != nil || !info.Mode().IsRegular() || info.Size() != 0 {
				return "", false
			}
		}
		if files[id] == nil {
			files[id] = make(installerRecords)
		}
		files[id][ext] = true
	}
	binding := a.Public + "/" + a.Serial + "/" + a.Device
	var receipt string
	for id, parts := range files {
		path := filepath.Join(dir, id)
		if parts.settled(path, binding, id, a.Serial) {
			continue
		}
		if len(prints) > 0 && len(parts) == 1 && parts["intent"] {
			i, ok := readIntent(path, binding, id)
			if ok && i.Receipt == "" && slices.Contains(prints, i.Digest) {
				continue
			}
		}
		if !restart || receipt != "" || !parts.stoppedOriginal(path, binding, id) {
			return "", false
		}
		receipt = id
	}
	return receipt, true
}

type installerRecords map[string]bool

func (parts installerRecords) stoppedOriginal(path, binding, id string) bool {
	i, ok := readIntent(path, binding, id)
	if !ok || !key.MatchString(i.Receipt) || !parts["intent"] {
		return false
	}
	// A partial answer, extra proof, paper attempt or incomplete delivery is unsafe.
	if len(parts) == 1 {
		return true
	}
	if len(parts) != 3 {
		return false
	}
	for ext := range parts {
		if retiredStop(ext, i) && parts.acknowledged(ext) {
			return true
		}
	}
	return false
}

func (parts installerRecords) settled(path, binding, id, serial string) bool {
	if !parts["intent"] || (!parts["answer"] && !parts["recovered"]) {
		return false
	}
	i, ok := readIntent(path, binding, id)
	if !ok && !parts.legacyPair(path, binding) {
		return false
	}
	var current Reply
	var retiredAnswer string
	if parts["answer"] {
		current = readAnswer(path+".answer", binding, id, i.Digest)
		if originalRequiresRecovery(current, id) {
			if !parts["recovered"] {
				return false
			}
			retiredAnswer = "delivery-" + fingerprint(current)
		} else if parts["recovered"] {
			if current.Error != "result_not_found" {
				return false
			}
		} else if current.Stop != "" || current.Error == "result_not_found" || current.Error == "invalid_response" || (current.Data == nil && current.Error == "") {
			return false
		}
	}
	if parts["recovered"] {
		current = readAnswer(path+".recovered", binding, id, i.Digest)
		if !verifiedRecovery(current, serial, i) {
			return false
		}
	}
	return parts.delivered(path, i, current, retiredAnswer)
}

// The reader owns both exact error formats. Neither one proves recovery
// or delivery. Earlier readers may expose just the journal-error check.
func originalRequiresRecovery(r Reply, id string) bool {
	if journal, ok := any(r).(interface{ journalFailure(string) bool }); ok && journal.journalFailure(id) {
		return true
	}
	sum, ok := any(r).(interface{ invalidSum(string) bool })
	return ok && sum.invalidSum(id)
}

// Old, plain-text intents may coexist with a modern installation. Their
// answer still has to pass readAnswer with this exact binding and UUID.
func (parts installerRecords) legacyPair(path, binding string) bool {
	if len(parts) != 2 || !parts["answer"] {
		return false
	}
	raw, err := readRecord(path + ".intent")
	if err != nil || string(raw) != binding {
		return false
	}
	raw, err = readRecord(path + ".answer")
	var old record
	return err == nil && decode(raw, &old) == nil && old.Digest == ""
}

// A non-empty end marker is durable before the notification enters the
// delivery queue. Require the exact answer, the producer's proof and both
// delivery files even when a restart interrupted that sequence.
func (parts installerRecords) printDelivery(path string, original Reply) (string, bool) {
	if !parts["paper"] {
		return "", !parts["paper.end"] && !parts["continue"]
	}
	if !parts["paper.end"] {
		return "", false
	}
	marker, err := readRecord(path + ".paper")
	if err != nil || !key.Match(marker) {
		return "", false
	}
	if parts["continue"] {
		reserved, err := readRecord(path + ".continue")
		if err != nil || string(reserved) != string(marker) {
			return "", false
		}
	}
	end, err := readRecord(path + ".paper.end")
	if err != nil {
		return "", false
	}
	// An empty file retires a watch without proving a print or creating a notice.
	if len(end) == 0 {
		return "", true
	}
	if !parts["answer"] || parts["recovered"] || original.Stop != "" || original.Error != "" || original.Data["uuid"] != original.ID || !key.Match(end) {
		return "", false
	}
	reader, ok := any(original).(interface{ originalPrintDigest(string) string })
	if !ok || reader.originalPrintDigest(path) != string(end) || string(end) == fingerprint(original) {
		return "", false
	}
	notice := "delivery-" + string(end)
	return notice, parts.acknowledged(notice)
}

func (parts installerRecords) acknowledged(marker string) bool {
	return parts[marker] && parts[marker+".ack"]
}

func (parts installerRecords) delivered(path string, i intent, current Reply, retiredAnswer string) bool {
	notice, ok := parts.printDelivery(path, current)
	if !ok {
		return false
	}
	// The receipt and any later print notice have independent acknowledgements.
	// A shift report may only have the print notice.
	for ext := range parts {
		if !strings.HasPrefix(ext, "delivery-") {
			continue
		}
		marker := strings.TrimSuffix(ext, ".ack")
		if marker == notice {
			continue
		}
		if !key.MatchString(i.Receipt) {
			return false
		}
		if parts[marker] && parts["recovered"] && (marker == retiredAnswer || retiredStop(marker, i)) {
			continue
		}
		if !parts.acknowledged(marker) || marker != "delivery-"+fingerprint(current) {
			return false
		}
	}
	return true
}

// Only after verifiedRecovery. Match both exact persistent stop formats
// without asking for another result or acknowledging any delivery ourselves.
func retiredStop(marker string, i intent) bool {
	stop := i.unresolved()
	withCause := struct {
		JournalError int `json:"service_journal_error"`
		Reply
	}{199, stop}
	return marker == "delivery-"+fingerprint(stop) || marker == "delivery-"+fingerprint(withCause)
}
