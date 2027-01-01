package agent

import (
	"context"
	"encoding/json"
	"maps"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"time"
)

// This isolated transport has no USB implementation. Its only writable
// operation is the correction approved by Integrations for this trial.
type trainingDriver interface {
	http.RoundTripper
	isolatedModel()
	driver
	receiptReader
}

// These inputs are independently bound to B by the single-use claim.
// The server retains only the original range and its digest for result reads.
type correctionTrial struct {
	Original, ID, Task string
	Before             position
	First              int
	History            string
	Total              float64
}

func (s correctionTrial) accepts(a Access, b Command) bool {
	if !a.Valid() || !uuid.MatchString(s.Original) || !uuid.MatchString(s.ID) || s.ID == s.Original ||
		b.ID != s.ID || b.Device != a.Device || b.Action != "submit" || b.Serial != "" ||
		b.Request == nil || b.Request.UUID != b.ID || len(b.Request.Tasks) != 1 ||
		b.Expires == nil || !b.Expires.After(time.Now()) || b.Correction == nil || b.Guard == nil ||
		b.Guard.FD == nil || b.Guard.Shift == nil || a.Serial != s.Before.Serial ||
		(position{a.Serial, b.Guard.FN, b.Guard.Registration, *b.Guard.Shift, *b.Guard.FD}) != s.Before {
		return false
	}
	task := b.Request.Tasks[0]
	items, _ := task["items"].([]any)
	return task["type"] == "sellCorrection" && task["correctionType"] == "self" &&
		len(items) > 0 && allowedTrainingFields(task) && s.Total > 0 && task["total"] == s.Total &&
		key.MatchString(s.Task) && fingerprint(task) == s.Task
}

func allowedTrainingFields(task object) bool {
	for _, field := range []string{"type", "correctionType", "correctionBaseDate", "taxationType", "operator", "payments", "items", "total"} {
		if task[field] == nil {
			return false
		}
	}
	return len(task) == 8
}

// A request cannot choose the model. The same private transport must own
// the authenticated exchange and the simulated device. USB is never passed.
func (c Cloud) model() trainingDriver {
	model, _ := c.client.Transport.(trainingDriver)
	return model
}

func (c Cloud) modelStep(ctx context.Context, a Access, j Journal, d trainingDriver, pending []Reply, batch exchange) ([]Reply, int) {
	b := batch.Commands[0]
	if !a.Valid() || ctx.Err() != nil || j.Dir == "" {
		return pending, 0
	}
	if b.Action == "state" || b.Action == "inventory" {
		if !b.validate(a) {
			return pending, 0
		}
		return []Reply{perform(d, a.Serial, b)}, http.StatusOK
	}
	s := b.Model
	b.Model = nil
	if s == nil || b.ID != s.ID || a.Serial != s.Before.Serial ||
		!(b.Action == "result" && b.validate(a) || s.accepts(a, b)) {
		return pending, 0
	}
	return s.execute(ctx, c, a, j, d, b, batch.requestID)
}

func (s correctionTrial) authorization() string {
	// The PHP reader and Go must both bind the same sorted JSON keys.
	var fields object
	raw, err := json.Marshal(s)
	if err != nil || decode(raw, &fields) != nil {
		return ""
	}
	return fingerprint(fields)
}

func (s correctionTrial) execute(ctx context.Context, cloud Cloud, a Access, j Journal, d trainingDriver, b Command, requestID string) ([]Reply, int) {
	status := http.StatusOK
	path := filepath.Join(j.Dir, b.ID)
	binding := a.Public + "/" + a.Serial + "/" + a.Device + "/" + fingerprint(s)
	if b.Action == "result" {
		return []Reply{s.lookup(ctx, d, path, binding)}, status
	}
	i := newIntent(binding, b)
	if _, err := os.Lstat(path + ".answer"); !os.IsNotExist(err) {
		return []Reply{readAnswer(path+".answer", binding, b.ID, i.Digest)}, status
	}
	raw, err := json.Marshal(i)
	if err != nil || !key.MatchString(i.Digest) || persist(path+".intent", raw) != nil {
		return []Reply{unknown(b.ID)}, status
	}
	// A restart, refused claim or lost ACK can only take the lookup path.
	if code := cloud.claim(ctx, a, b.ID, requestID, s.authorization()); code != http.StatusOK {
		if code == http.StatusUnauthorized || code == http.StatusForbidden {
			return nil, code
		}
		return []Reply{unknown(b.ID)}, status
	}
	state, ok := s.verifyHistory(ctx, d, a.Device, s.Before.FD)
	if !ok || !b.matches(state, a.Serial) || !journalEmpty(d, b.ID) || !b.Expires.After(time.Now()) || ctx.Err() != nil {
		return []Reply{unknown(b.ID)}, status
	}
	task := maps.Clone(b.Request.Tasks[0])
	task["customParameters"] = []object{{"id": 100, "value": "{" + strings.ToUpper(b.ID) + "}"}}
	_, code := d.call(task, b.Expires)
	if code != 0 {
		return []Reply{unknown(b.ID)}, status
	}
	// Even a successful ProcessJson must have independent evidence for B.
	return []Reply{s.lookup(ctx, d, path, binding)}, status
}

func (s correctionTrial) lookup(ctx context.Context, d trainingDriver, path, binding string) Reply {
	i, ok := readIntent(path, binding, s.ID)
	if !ok || i.Receipt != "" {
		return unknown(s.ID)
	}
	if _, err := os.Lstat(path + ".answer"); !os.IsNotExist(err) {
		return readAnswer(path+".answer", binding, s.ID, i.Digest)
	}
	answer, ok := s.readCorrection(ctx, d)
	if !ok || ctx.Err() != nil || !i.saveAnswer(path+".answer", answer) {
		return unknown(s.ID)
	}
	return answer
}
