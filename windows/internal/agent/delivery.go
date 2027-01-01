package agent

import (
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"strings"
)

// Delivery of a receipt is independent of permission to register it.
// A failed post keeps its original reply, never a document or a command.
type deliveries struct {
	waiting []Reply
	failed  string
}

// A state reply may release a copy for dispatch in this very exchange.
// Deliver the completion from the same observation before that decision.
func (q *deliveries) withPrintNotice(sent []Reply) []Reply {
	if len(sent) != 1 || q.failed == sent[0].ID {
		return sent
	}
	if blocked, ok := sent[0].registerBlocked(); !ok || blocked {
		return sent
	}
	for _, r := range q.waiting {
		if r.isPrintNotice() {
			return []Reply{sent[0], r}
		}
	}
	return sent
}

// Result reads and print observations share an ID but have independent
// acknowledgements. A retry of the fiscal answer must not eat the notice.
func (q *deliveries) forget(delivered Reply) {
	q.waiting = slices.DeleteFunc(q.waiting, func(r Reply) bool {
		return r.ID == delivered.ID && r.isPrintNotice() == delivered.isPrintNotice()
	})
}

func (q *deliveries) next(j Journal, a Access, sent, pending []Reply, status int) []Reply {
	if status == http.StatusOK {
		q.failed = ""
		for _, r := range sent {
			j.acknowledge(r)
			q.forget(r)
		}
		if len(pending) == 1 {
			q.forget(pending[0])
		} else if len(q.waiting) > 0 {
			retry := q.waiting[0]
			q.waiting = q.waiting[1:]
			return []Reply{retry}
		}
		return pending
	}
	if len(sent) == 2 && sent[1].isPrintNotice() {
		// If a combined poll is rejected, retry the state independently.
		// The notice stays queued and the local copy guard still applies.
		q.failed = sent[0].ID
		return sent[:1]
	}
	if len(pending) != 1 {
		return pending
	}
	r := pending[0]
	rejected := (r.Stop == "unresolved_document" || r.isPrintNotice()) && (status == http.StatusConflict || status == http.StatusUnprocessableEntity)
	temporary := status == 0 || status >= 500 && status <= 599
	if !rejected && !temporary {
		return pending
	}
	if !j.receiptReply(a, r) {
		return pending
	}
	// Preserve the immediate retry after an isolated lost response. If it
	// also fails, allow a normal authenticated poll before the next retry.
	j.markDelivery(r)
	if !rejected && q.failed != r.ID {
		q.failed = r.ID
		return pending
	}
	q.failed = ""
	q.forget(r)
	q.waiting = append(q.waiting, r)
	return []Reply{}
}

func (j Journal) receiptReply(a Access, r Reply) bool {
	if !uuid.MatchString(r.ID) {
		return false
	}
	i, ok := readIntent(filepath.Join(j.Dir, r.ID), a.Public+"/"+a.Serial+"/"+a.Device, r.ID)
	return ok && (key.MatchString(i.Receipt) || r.isPrintNotice())
}

func (j Journal) deliveryPath(r Reply) string {
	return filepath.Join(j.Dir, r.ID+".delivery-"+fingerprint(r))
}

// Journal ACLs allow creation without deletion. An empty marker binds the
// existing, checksummed answer to this delivery. No duplicate data on disk.
func (j Journal) markDelivery(r Reply) {
	path := j.deliveryPath(r)
	if _, err := os.Lstat(path); os.IsNotExist(err) {
		_ = persist(path, nil)
	}
}

func (j Journal) acknowledge(r Reply) {
	if !uuid.MatchString(r.ID) {
		return
	}
	path := j.deliveryPath(r)
	if _, err := os.Lstat(path); err == nil {
		_ = persist(path+".ack", nil)
	}
}

func (j Journal) pendingDeliveries(a Access) deliveries {
	var q deliveries
	entries, err := os.ReadDir(j.Dir)
	if err != nil {
		return q
	}
	for _, entry := range entries {
		id, digest, ok := strings.Cut(entry.Name(), ".delivery-")
		if !ok || !uuid.MatchString(id) || !key.MatchString(digest) || !entry.Type().IsRegular() {
			continue
		}
		if _, err := os.Lstat(filepath.Join(j.Dir, entry.Name()) + ".ack"); !os.IsNotExist(err) {
			continue
		}
		if r, ok := j.restoreDelivery(a, id, digest); ok {
			q.forget(r)
			q.waiting = append(q.waiting, r)
		}
	}
	for _, entry := range entries {
		id, ok := strings.CutSuffix(entry.Name(), ".paper.end")
		if ok && uuid.MatchString(id) && entry.Type().IsRegular() {
			if notice, ok := j.pendingPrint(a, id); ok {
				q.forget(notice)
				q.waiting = append(q.waiting, notice)
			}
		}
	}
	return q
}

func (j Journal) restoreDelivery(a Access, id, digest string) (Reply, bool) {
	path := filepath.Join(j.Dir, id)
	i, ok := readIntent(path, a.Public+"/"+a.Serial+"/"+a.Device, id)
	if !ok || !key.MatchString(i.Receipt) {
		return Reply{}, false
	}
	// An independently verified result supersedes every older stop for
	// this UUID, including a stop whose acknowledgement was lost.
	r := readAnswer(path+".recovered", i.Binding, id, i.Digest)
	if verifiedRecovery(r, a.Serial, i) {
		return r, fingerprint(r) == digest
	}
	r = readAnswer(path+".answer", i.Binding, id, i.Digest)
	if fingerprint(r) == digest {
		return r, true
	}
	if r.Error == "result_not_found" || r.journalFailure(id) {
		stop := i.unresolved()
		if fingerprint(stop) == digest {
			return stop, true
		}
		stop.JournalError = journalError
		if fingerprint(stop) == digest {
			return stop, true
		}
	}
	return Reply{}, false
}
