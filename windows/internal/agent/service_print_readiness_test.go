package agent

import (
	"encoding/json"
	"maps"
	"os"
	"path/filepath"
	"testing"
)

// A notification can follow the same answer without changing it, for
// both a receipt and a shift report. Older readers cannot prove its digest.
func TestInstallerRequiresAcknowledgedOriginalPrint(t *testing.T) {
	_, supported := any(Reply{}).(interface{ originalPrintDigest(string) string })
	for _, mode := range []string{"receipt", "report", "automatic", "old end", "empty end with notice", "not queued", "ack missing", "marker missing", "unknown notice", "wrong answer", "bad end", "bad paper", "other continuation", "another delivery", "original pending"} {
		t.Run(mode, func(t *testing.T) {
			a, c, dir := sampleAccess(), sale(t), t.TempDir()
			if mode == "report" {
				c.Request.Tasks = []object{{"type": "closeShift"}}
			}
			i := newIntent(a.Public+"/"+a.Serial+"/"+a.Device, c)
			path := filepath.Join(dir, c.ID)
			write := func(ext string, data []byte) {
				t.Helper()
				if err := persist(path+ext, data); err != nil {
					t.Fatal(err)
				}
			}
			raw, err := json.Marshal(i)
			if err != nil {
				t.Fatal(err)
			}
			write(".intent", raw)
			result := object{"warnings": object{"notPrinted": true}}
			rows := []object{{"status": "ready", "result": result}}
			answer := Reply{ID: c.ID, Data: object{"uuid": c.ID, "results": rows}}
			notice := Reply{ID: c.ID, Data: object{"uuid": c.ID, "results": rows, "service_original_printed": true}}
			digest := fingerprint(notice)
			if mode == "wrong answer" {
				answer.Data["uuid"] = a.ID
			}
			if !i.saveAnswer(path+".answer", answer) {
				t.Fatal("answer")
			}
			if mode != "report" {
				original := ".delivery-" + fingerprint(answer)
				write(original, nil)
				if mode != "original pending" {
					write(original+".ack", nil)
				}
			}
			marker := []byte(fingerprint("observation"))
			if mode == "bad paper" {
				marker = []byte("bad")
			}
			write(".paper", marker)
			if mode == "other continuation" {
				marker = []byte(fingerprint("other"))
			}
			if mode != "automatic" {
				write(".continue", marker)
			}
			switch mode {
			case "old end", "empty end with notice":
				write(".paper.end", nil)
			case "bad end":
				write(".paper.end", []byte("partial"))
			case "unknown notice":
				digest = fingerprint("unrelated")
				write(".paper.end", []byte(digest))
			default:
				write(".paper.end", []byte(digest))
			}
			if mode != "old end" && mode != "not queued" {
				if mode != "marker missing" {
					write(".delivery-"+digest, nil)
				}
				if mode != "ack missing" {
					write(".delivery-"+digest+".ack", nil)
				}
			}
			if mode == "another delivery" {
				other := ".delivery-" + fingerprint("third")
				write(other, nil)
				write(other+".ack", nil)
			}
			snapshot := func() map[string]string {
				t.Helper()
				entries, err := os.ReadDir(dir)
				if err != nil {
					t.Fatal(err)
				}
				files := make(map[string]string)
				for _, entry := range entries {
					raw, err := os.ReadFile(filepath.Join(dir, entry.Name()))
					if err != nil {
						t.Fatal(err)
					}
					files[entry.Name()] = string(raw)
				}
				return files
			}
			before := snapshot()
			want := mode == "old end" || supported && (mode == "receipt" || mode == "report" || mode == "automatic")
			if got := ReadyForReplacement(dir, a); got != want {
				t.Fatalf("ready = %v, want %v", got, want)
			}
			if !maps.Equal(before, snapshot()) {
				t.Fatal("journal changed")
			}
		})
	}
}
