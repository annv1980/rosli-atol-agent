package agent

import (
	"context"
	"path/filepath"
	"strconv"
	"testing"
)

// Exercise the consumer's two optional interfaces on a persisted value.
// Recognizing an original driver error never certifies the later result.
func TestOriginalErrorContractWithSeparateVerifiedRecovery(t *testing.T) {
	for _, code := range []int{199, 16} {
		t.Run(strconv.Itoa(code), func(t *testing.T) {
			a, j, c := sampleAccess(), Journal{t.TempDir()}, sale(t)
			path := filepath.Join(j.Dir, c.ID)
			binding := a.Public + "/" + a.Serial + "/" + a.Device
			j.execute(t.Context(), a, c, func(context.Context, string, Command) Reply { return driverFailure(c.ID, code) })
			i, ok := readIntent(path, binding, c.ID)
			if !ok {
				t.Fatal("intent")
			}
			original := readAnswer(path+".answer", binding, c.ID, i.Digest)
			journal, hasJournal := any(original).(interface{ journalFailure(string) bool })
			sum, hasSum := any(original).(interface{ invalidSum(string) bool })
			if !hasJournal || !hasSum || journal.journalFailure(c.ID) != (code == 199) || sum.invalidSum(c.ID) != (code == 16) ||
				journal.journalFailure(a.ID) || sum.invalidSum(a.ID) {
				t.Fatal("incompatible classification")
			}
			if verifiedRecovery(original, a.Serial, i) {
				t.Fatal("error mistaken for fiscal proof")
			}
			e := specimen(c.ID, false)
			found := j.recoverMissing(t.Context(), a, resultOf(c), func(_ context.Context, s string, cmd Command) Reply { return inspectReceipt(e, s, cmd, *cmd.check) }, original)
			stored := readAnswer(path+".recovered", binding, c.ID, i.Digest)
			if !verifiedRecovery(stored, a.Serial, i) || fingerprint(found) != fingerprint(stored) || stored.journalFailure(c.ID) || stored.invalidSum(c.ID) ||
				fingerprint(original) != fingerprint(readAnswer(path+".answer", binding, c.ID, i.Digest)) {
				t.Fatal("inconsistent evidence pair")
			}
			if (code == 16 && stored.JournalError != 0) || (code == 199 && stored.JournalError != 199) {
				t.Fatal("conflated 16 and 199")
			}
		})
	}
}

func TestOriginalErrorContractRejectsOtherShapes(t *testing.T) {
	id := sampleAccess().ID
	for _, code := range []int{16, 199} {
		for _, variant := range []string{"null", "different_uuid", "other_code", "extra_field", "wrong_type"} {
			r := driverFailure(id, code)
			task := r.Data["results"].([]object)[0]
			switch variant {
			case "null":
				task["result"] = nil
			case "different_uuid":
				r.Data["uuid"] = sampleAccess().Public
			case "other_code":
				task["error"] = object{"code": 17}
			case "wrong_type":
				task["error"] = object{"code": strconv.Itoa(code)}
			case "extra_field":
				task["extra"] = true
			}
			if r.journalFailure(id) || r.invalidSum(id) {
				t.Fatal(code, variant)
			}
		}
	}
}
