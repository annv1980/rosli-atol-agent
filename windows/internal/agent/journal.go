package agent

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"os"
	"path/filepath"
	"time"
)

// Immutable intent survives even when the child exits without an answer.
type Journal struct{ Dir string }
type record struct {
	Binding  string
	Reply    Reply
	Checksum string
	Digest   string `json:",omitempty"`
}

func (r record) checksum() string {
	r.Checksum = ""
	return fingerprint(r)
}

func persist(path string, data []byte) error {
	f, err := os.OpenFile(path, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0600)
	if err != nil {
		return err
	}
	return writeAndSync(f, data)
}

type durableFile interface {
	Write([]byte) (int, error)
	Sync() error
	Close() error
}

func writeAndSync(f durableFile, data []byte) error {
	n, err := f.Write(data)
	if err == nil && n != len(data) {
		err = io.ErrShortWrite
	}
	if err == nil {
		err = f.Sync()
	}
	return errors.Join(err, f.Close())
}
func readRecord(name string) ([]byte, error) {
	f, err := os.Open(name)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	return io.ReadAll(io.LimitReader(f, maxExchange+1))
}

func unknown(id string) Reply { return Reply{ID: id, Error: "result_not_found"} }
func readAnswer(file, binding, id, digest string) Reply {
	raw, err := readRecord(file)
	var r record
	if err != nil || decode(raw, &r) != nil || r.Checksum != r.checksum() {
		return unknown(id)
	}
	if r.Binding != binding || r.Reply.ID != id || digest != "" && digest != r.Digest {
		return invalid(id)
	}
	return r.Reply
}

type DeviceCall func(context.Context, string, Command) Reply

func invalid(id string) Reply { return Reply{ID: id, Error: "invalid_response"} }

func (c *Command) validate(a Access) bool {
	if c.Action == "inventory" && c.Device == "default" {
		c.Device = a.Device
	}
	if c.DocumentID != "" && (c.Action != "state" || !uuid.MatchString(c.DocumentID) ||
		c.DocumentID == c.ID || c.CopyFD != 0 || c.Serial != "") {
		return false
	}
	if c.CopyFD != 0 && (c.Action != "state" || c.CopyFD < 1) {
		return false
	}
	if c.Model != nil || !uuid.MatchString(c.ID) || c.Device != a.Device || c.Serial != "" && c.Serial != a.Serial {
		return false
	}
	switch c.Action {
	case "result", "inventory", "state":
		return c.Request == nil && c.Guard == nil && c.Correction == nil && (c.Action == "result" || c.Expires != nil && c.Expires.After(time.Now()))
	case "submit", "test_print":
		return c.validDocument(a.Serial)
	}
	return false
}

// A legacy or answer-only restore can still answer a lookup. When both
// modern files are present they must refer to the same immutable command.
func savedResult(path, binding, id string) Reply {
	previous, ok := readIntent(path, binding, id)
	r := readAnswer(path+".answer", binding, id, previous.Digest)
	if r.Error == "result_not_found" && ok {
		return previous.unresolved()
	}
	return r
}

func (j Journal) execute(ctx context.Context, a Access, c Command, invoke DeviceCall) Reply {
	if !c.validate(a) || ctx.Err() != nil {
		return invalid(c.ID)
	}
	path := filepath.Join(j.Dir, c.ID)
	binding := a.Public + "/" + a.Serial + "/" + a.Device
	switch c.Action {
	case "result":
		return savedResult(path, binding, c.ID)
	case "inventory", "state":
		return invoke(ctx, a.Serial, c)
	}
	i := newIntent(binding, c)
	raw, err := json.Marshal(i)
	if err != nil || i.Digest == "" {
		return invalid(c.ID)
	}
	if _, err := os.Lstat(path + ".answer"); !os.IsNotExist(err) {
		if saved, ok := readIntent(path, binding, c.ID); ok && saved.Digest != i.Digest {
			return invalid(c.ID)
		}
		return readAnswer(path+".answer", binding, c.ID, i.Digest)
	}
	// Even a partial restore of a journal must not reissue a
	// document when only a proof or print attempt survived.
	for _, ext := range []string{".recovered", ".continue", ".paper", ".paper.end"} {
		if _, err := os.Lstat(path + ext); !os.IsNotExist(err) {
			return unknown(c.ID)
		}
	}
	if err := persist(path+".intent", raw); err != nil {
		if os.IsExist(err) {
			if saved, ok := readIntent(path, binding, c.ID); ok && saved.Digest != i.Digest {
				return invalid(c.ID)
			}
			return readAnswer(path+".answer", binding, c.ID, i.Digest)
		}
		return Reply{ID: c.ID, Error: "unavailable"}
	}
	kind := c.Request.Tasks[0]["type"]
	if i.Receipt != "" || kind == "openShift" || kind == "closeShift" {
		c.check = &i
	}
	// A lost notice can leave an older server unaware of the original.
	if kind == "printFnDocument" && !j.mayPrintCopy(a, c) {
		return invalid(c.ID)
	}
	reply := invoke(ctx, a.Serial, c)
	if reply.ID != c.ID || reply.Stop != "" {
		return i.unresolved()
	}
	if reply.Error != "" || reply.Data == nil {
		switch reply.Error {
		case "unavailable", "registration_timeout", "invalid_response", "wrong_device":
			// Only known preflight errors can be replayed as such. A dead
			// worker cannot establish which side of ProcessJson it reached.
			reply.Data = nil
		default:
			return i.unresolved()
		}
	}
	if !i.saveAnswer(path+".answer", reply) {
		return i.unresolved()
	}
	return reply
}

func (i intent) saveAnswer(file string, reply Reply) bool {
	r := record{Binding: i.Binding, Reply: reply, Digest: i.Digest}
	r.Checksum = r.checksum()
	raw, err := json.Marshal(r)
	return err == nil && len(raw) <= maxExchange && persist(file, raw) == nil
}
