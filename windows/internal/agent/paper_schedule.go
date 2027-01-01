package agent

import (
	"context"
	"os"
	"path/filepath"
	"slices"
	"strings"
)

// Only local observations made in the original driver session can enter
// this queue. A server result lookup cannot manufacture an interruption.
type paperQueue []string

func (q *paperQueue) add(j Journal, id string) {
	if !uuid.MatchString(id) || slices.Contains(*q, id) {
		return
	}
	path := filepath.Join(j.Dir, id)
	if info, err := os.Lstat(path + ".paper"); err != nil || !info.Mode().IsRegular() || info.Size() != 64 {
		return
	}
	if _, err := os.Lstat(path + ".paper.end"); !os.IsNotExist(err) {
		return
	}
	*q = append(*q, id)
}

func (j Journal) interruptedReceipts() paperQueue {
	var q paperQueue
	entries, err := os.ReadDir(j.Dir)
	if err == nil {
		for _, entry := range entries {
			if id, ok := strings.CutSuffix(entry.Name(), ".paper"); ok {
				q.add(j, id)
			}
		}
	}
	return q
}

func (r Reply) registerBlocked() (bool, bool) {
	state, _ := r.Data["queueStatus"].(object)
	blocked, known := state["isBlocked"].(bool)
	return blocked, known
}

// Prefer the live driver. Opening another child would discard the
// counters needed to confirm this original. Idle reads never start USB.
func (q *paperQueue) nextObservation(ctx context.Context, j Journal, pending []Reply) string {
	live := -1
	if slot, _ := ctx.Value(childSlotKey{}).(*childSlot); slot != nil && slot.id != "" {
		live = slices.Index(*q, slot.id)
	}
	if len(pending) > 0 {
		r := pending[0]
		if r.Data["uuid"] == r.ID || r.Stop != "" {
			q.add(j, r.ID)
			return ""
		}
		if blocked, known := r.registerBlocked(); !known || !blocked && live < 0 {
			return ""
		}
	}
	if len(*q) == 0 {
		return ""
	}
	index := max(live, 0)
	id := (*q)[index]
	*q = slices.Delete(*q, index, index+1)
	return id
}

// No goroutine or sleep. A state read for B can be the last turn
// in the original driver that still knows A's closing counters.
func (q *paperQueue) tick(ctx context.Context, a Access, j Journal, pending []Reply, invoke DeviceCall) (notice Reply) {
	if ctx.Err() != nil {
		return
	}
	id := q.nextObservation(ctx, j, pending)
	if id == "" {
		return
	}
	path := filepath.Join(j.Dir, id)
	i, ok := readIntent(path, a.Public+"/"+a.Serial+"/"+a.Device, id)
	if !ok || i.Receipt != "" && !key.MatchString(i.Receipt) {
		return
	}
	r := invoke(ctx, a.Serial, Command{Action: "paper", ID: id, Device: a.Device, check: &i})
	if r.ID == id && r.isPrintNotice() {
		if saved, ok := j.pendingPrint(a, id); ok && fingerprint(r) == fingerprint(saved) {
			return saved
		}
	}
	if r.ID == id && r.keepPaperWatch(path) {
		q.add(j, id)
	}
	return
}

// An unavailable USB child may have failed either side of ContinuePrint.
// Only a proven absence of the reservation permits another observation.
func (r Reply) keepPaperWatch(path string) bool {
	switch r.Error {
	case "":
		return true
	case "unavailable":
		_, err := os.Lstat(path + ".continue")
		return os.IsNotExist(err)
	default:
		return false
	}
}
