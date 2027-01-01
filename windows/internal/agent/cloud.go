package agent

import (
	"context"
	"net/http"
	"time"
)

type commandWaitKey struct{}
type commandWait struct{ wake *bool }

// The server can spend the idle interval listening. Allow a single immediate
// wake, but pace a peer that repeatedly returns early with no work.
func (w commandWait) delay(start time.Time, consecutive bool) time.Duration {
	if *w.wake && !consecutive {
		return 0
	}
	return max(0, 1500*time.Millisecond-time.Since(start))
}

func (c Cloud) step(ctx context.Context, a Access, j Journal, pending []Reply, invoke DeviceCall) ([]Reply, int) {
	batch, status := c.poll(ctx, a, false, pending)
	if status != 200 {
		return pending, status
	}
	if len(batch.Commands) == 0 {
		return []Reply{}, status
	}
	if model := c.model(); model != nil {
		return c.modelStep(ctx, a, j, model, pending, batch)
	}
	cmd := batch.Commands[0]
	if !cmd.validate(a) || ctx.Err() != nil {
		return pending, 0
	}
	r := j.execute(ctx, a, cmd, c.receiptCall(a, batch.requestID, invoke, &status))
	if cmd.Action == "result" && r.needsLookup(cmd.ID) {
		r = j.recoverMissing(ctx, a, cmd, invoke, r)
	}
	return []Reply{r}, status
}

// Probing never reserves work. A lost activation reply can be recovered
// even after the installer expires, using only the service's own key.
func (c Cloud) Connect(ctx context.Context, a Access, probe func() bool) bool {
	if !a.Valid() {
		return false
	}
	_, status := c.poll(ctx, a, true, []Reply{})
	if status == 200 {
		return true
	}
	if status != 401 {
		return false
	}
	target, ok := c.Read(ctx, a.ID, a.Secret)
	return ok && !target.Restore && target.Public == a.Public && target.Device == a.Device && (target.Serial == "" || target.Serial == a.Serial) &&
		probe() && c.bind(ctx, a)
}

func (c Cloud) Run(ctx context.Context, a Access, j Journal, invoke DeviceCall, reload func() (Access, error)) {
	slot := &childSlot{}
	defer slot.release()
	ctx = context.WithValue(ctx, childSlotKey{}, slot)
	var connected, expedited, woken bool
	delivery := j.pendingDeliveries(a)
	papers := j.interruptedReceipts()
	pending := []Reply{}
	for ctx.Err() == nil {
		delay := 2 * time.Second
		if !connected {
			if latest, err := reload(); err == nil && latest.Token == a.Token {
				a, _ = a.Renew(latest)
			}
			connected = c.Connect(ctx, a, func() bool {
				r := invoke(ctx, a.Serial, Command{Action: "identify", Device: a.Device})
				info, _ := r.Data["deviceInfo"].(object)
				return r.Error == "" && info["serial"] == a.Serial
			})
		}
		if connected {
			var status int
			sent := delivery.withPrintNotice(pending)
			previous := slot.prepared
			var wait commandWait
			pollCtx := ctx
			if len(sent) == 0 && len(delivery.waiting) == 0 && len(papers) == 0 {
				pollCtx = context.WithValue(ctx, commandWaitKey{}, &wait)
			}
			start := time.Now()
			pending, status = c.step(pollCtx, a, j, sent, invoke)
			slot.afterExchange(previous, status, pending)
			var notice Reply
			if status == http.StatusOK {
				notice = papers.tick(ctx, a, j, pending, invoke)
			}
			pending = delivery.next(j, a, sent, pending, status)
			if notice.ID != "" {
				if len(pending) == 0 {
					pending = []Reply{notice}
				} else {
					delivery.waiting = append(delivery.waiting, notice)
				}
			}
			if status == 401 || status == 403 {
				connected = false
			}
			if len(pending) > 0 && status == http.StatusOK {
				delay = 750 * time.Millisecond
				if len(pending) == 1 && slot.immediate(previous, pending[0], expedited) {
					delay = 0
				}
			}
			// A second consecutive handoff must finish the same document.
			expedited = delay == 0
			if status == http.StatusOK && len(pending) == 0 && wait.wake != nil {
				delay = wait.delay(start, woken)
			} else if status == http.StatusOK && len(pending) == 0 && len(sent) == 1 && slot.standby != nil &&
				sent[0].Data["uuid"] == sent[0].ID && !sent[0].isPrintNotice() {
				// Arm the idle poll after acknowledging a completed document.
				delay = 0
			}
			woken = wait.wake != nil && *wait.wake
		}
		select {
		case <-ctx.Done():
			return
		case <-time.After(delay):
		}
	}
}
