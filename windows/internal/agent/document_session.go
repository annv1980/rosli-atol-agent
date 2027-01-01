package agent

import (
	"bufio"
	"context"
	"encoding/json"
	"path/filepath"
	"time"
)

// The server names exactly one possible successor to a fiscal state read.
// Neither the state nor the association authorizes a write.
type documentSession struct {
	serial, device, id string
	expires            time.Time
}

func sessionFor(job work, r Reply) *documentSession {
	c := job.Command
	blocked, known := r.registerBlocked()
	if c.DocumentID == "" || job.Check != nil || c.Action != "state" || !device.MatchString(c.Device) ||
		!c.validate(Access{Device: c.Device, Serial: job.Serial}) || r.ID != c.ID || r.Error != "" || !known || blocked {
		return nil
	}
	return &documentSession{job.Serial, c.Device, c.DocumentID, *c.Expires}
}

func (s *documentSession) matches(job work) bool {
	c := job.Command
	if job.Serial != s.serial || c.Device != s.device || c.ID != s.id || c.Action != "submit" ||
		c.DocumentID != "" || c.Serial != "" || c.CopyFD != 0 || c.Expires == nil || !c.Expires.Equal(s.expires) ||
		!c.validDocument(s.serial) || job.Check == nil || *job.Check != newIntent(job.Check.Binding, c) {
		return false
	}
	switch c.Request.Tasks[0]["type"] {
	case "sell", "openShift", "closeShift":
		return true
	}
	return false
}

func sessionRead(job work, bound Access) bool {
	c := job.Command
	return job.Serial == bound.Serial && job.Check == nil && c.DocumentID != "" && c.validate(bound)
}

// A completed call can offer the driver for another state read. Any warning,
// failed verification, interrupted print or unknown outcome closes the session.
func completedDocument(c Command, r Reply) bool {
	if r.ID != c.ID || r.Stop != "" || r.Error != "" || r.Data["uuid"] != c.ID {
		return false
	}
	results, ok := r.Data["results"].([]object)
	if !ok || len(results) != 1 || results[0]["status"] != "ready" {
		return false
	}
	result, ok := results[0]["result"].(object)
	if !ok || result["fiscalParams"] == nil {
		return false
	}
	warnings, _ := result["warnings"].(object)
	for _, warning := range warnings {
		if warning != false {
			return false
		}
	}
	return true
}

// A new state read can prepare exactly one document. Consume one more frame,
// after the parent's journal write and (for a sale) successful server claim.
// runJob will read and check the physical register again before ProcessJson.
func (j Journal) prepareDocument(ctx context.Context, job work, d printingDevice, reader *bufio.Scanner, output *json.Encoder) (work, bool) {
	r := j.runJob(ctx, job, d)
	session := sessionFor(job, r)
	msg := childReply{Reply: r}
	if session != nil {
		msg.Next = awaitDocument
	}
	if output.Encode(msg) != nil || session == nil {
		return work{}, false
	}
	next, ok := readWork(reader)
	if !ok || ctx.Err() != nil || !session.matches(next) || j.Dir == "" {
		return work{}, false
	}
	saved, ok := readIntent(filepath.Join(j.Dir, session.id), next.Check.Binding, session.id)
	next.Command.paired = ok && saved == *next.Check
	return next, next.Command.paired
}
