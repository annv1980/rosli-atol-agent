package agent

import (
	"context"
	"io"
	"os"
	"path/filepath"
	"testing"
)

type faultFile struct {
	fault  string
	closed bool
}

func (f *faultFile) Write(data []byte) (int, error) {
	if f.fault == "short" {
		return len(data) - 1, nil
	}
	if f.fault == "write" {
		return 0, io.ErrClosedPipe
	}
	return len(data), nil
}
func (f *faultFile) Sync() error {
	if f.fault == "sync" {
		return io.ErrClosedPipe
	}
	return nil
}
func (f *faultFile) Close() error {
	f.closed = true
	if f.fault == "close" {
		return io.ErrClosedPipe
	}
	return nil
}

func TestEveryDurabilityFailureRejectsRecord(t *testing.T) {
	for _, fault := range []string{"short", "write", "sync", "close", ""} {
		f := &faultFile{fault: fault}
		err := writeAndSync(f, []byte("synthetic"))
		if !f.closed || (err == nil) != (fault == "") {
			t.Fatal(fault)
		}
	}
}

func TestRestartWithDamagedJournalOrSwappedAnswers(t *testing.T) {
	a := sampleAccess()
	c := sale(t)
	for _, fault := range []string{"truncated", "corrupt_intent", "legacy_intent", "lost", "another_uuid", "another_binding"} {
		t.Run(fault, func(t *testing.T) {
			j := Journal{t.TempDir()}
			path := filepath.Join(j.Dir, c.ID)
			if r := j.execute(t.Context(), a, c, invokeFake(&fakeDevice{})); r.Data == nil {
				t.Fatal("fixture")
			}
			change := func(ext string, data []byte) {
				if err := os.WriteFile(path+ext, data, 0600); err != nil {
					t.Fatal(err)
				}
			}
			switch fault {
			case "truncated", "corrupt_intent", "legacy_intent":
				change(".answer", []byte(`{"Binding":`))
				if fault == "corrupt_intent" {
					change(".intent", []byte("{"))
				}
				if fault == "legacy_intent" {
					change(".intent", []byte(a.Public+"/"+a.Serial+"/"+a.Device))
				}
			case "lost":
				j = Journal{t.TempDir()}
			case "another_uuid":
				other := sale(t)
				other.Request.UUID = a.ID
				other.ID = a.ID
				if r := j.execute(t.Context(), a, other, invokeFake(&fakeDevice{})); r.Data == nil {
					t.Fatal("second fixture")
				}
				raw, err := os.ReadFile(filepath.Join(j.Dir, other.ID+".answer"))
				if err != nil {
					t.Fatal(err)
				}
				change(".answer", raw)
			case "another_binding":
				aCopy := a
				aCopy.Public = a.ID
				if r := j.execute(t.Context(), aCopy, resultOf(c), noDevice(t)); r.Data != nil || r.Stop != "" {
					t.Fatal("foreign answer")
				}
				return
			}
			r := (Journal{j.Dir}).execute(t.Context(), a, resultOf(c), noDevice(t))
			if r.Data != nil || r.Error == "" && r.Stop == "" {
				t.Fatal("false proof")
			}
			if fault != "lost" && j.execute(t.Context(), a, c, noDevice(t)).Data != nil {
				t.Fatal("bad submit replay")
			}
		})
	}
}

func TestPreflightFailureReplaysWithoutClaimingFiscalSuccess(t *testing.T) {
	j := Journal{t.TempDir()}
	a := sampleAccess()
	c := sale(t)
	r := j.execute(t.Context(), a, c, func(context.Context, string, Command) Reply { return Reply{ID: c.ID, Error: "unavailable"} })
	later := (Journal{j.Dir}).execute(t.Context(), a, resultOf(c), noDevice(t))
	for _, v := range []Reply{r, later} {
		if v.Error != "unavailable" || v.Stop != "" || v.Data != nil {
			t.Fatal("wrong stage")
		}
	}
}

func TestRollbackCannotMixDifferentVersionsOfSameUUID(t *testing.T) {
	a := sampleAccess()
	c := sale(t)
	original, other := Journal{t.TempDir()}, Journal{t.TempDir()}
	original.execute(t.Context(), a, c, invokeFake(&fakeDevice{}))
	changed := sale(t)
	changed.Request.Tasks[0]["items"].([]any)[0].(object)["name"] = "second_product"
	other.execute(t.Context(), a, changed, invokeFake(&fakeDevice{}))
	answer, err := os.ReadFile(filepath.Join(other.Dir, c.ID+".answer"))
	if err != nil {
		t.Fatal(err)
	}
	if err = os.WriteFile(filepath.Join(original.Dir, c.ID+".answer"), answer, 0600); err != nil {
		t.Fatal(err)
	}
	for _, cmd := range []Command{c, changed, resultOf(c)} {
		if r := original.execute(t.Context(), a, cmd, noDevice(t)); r.Data != nil || r.Error != "invalid_response" {
			t.Fatal("mixed records accepted")
		}
	}
	for _, ext := range []string{".recovered", ".continue", ".paper"} {
		j := Journal{t.TempDir()}
		if err := persist(filepath.Join(j.Dir, c.ID+ext), nil); err != nil {
			t.Fatal(err)
		}
		if r := j.execute(t.Context(), a, c, noDevice(t)); r.Error != "result_not_found" {
			t.Fatal("partial restore")
		}
	}
}
