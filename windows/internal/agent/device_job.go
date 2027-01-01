package agent

import "context"

// Local pipe only. Check is populated by the service from its journal,
// never by the remote command decoder. The child determines its own path.
type work struct {
	Serial  string
	Command Command
	Check   *intent `json:",omitempty"`
}

type localDevice interface {
	driver
	paperDevice
}

func (j Journal) runJob(ctx context.Context, job work, d localDevice) Reply {
	c := job.Command
	if job.Check == nil {
		return perform(d, job.Serial, c)
	}
	i := *job.Check
	if c.ID != i.ID || !uuid.MatchString(i.ID) {
		return unknown(c.ID)
	}
	switch c.Action {
	case "submit":
		r := perform(d, job.Serial, c)
		if j.Dir != "" && key.MatchString(i.Receipt) && r.Data != nil && i == newIntent(i.Binding, c) {
			j.recordInterruption(ctx, job.Serial, i, r, d)
		}
		return r
	case "paper":
		if j.Dir == "" || c.Request != nil || c.Guard != nil || c.Correction != nil {
			return unknown(c.ID)
		}
		return j.paperJob(ctx, job.Serial, i, d)
	default:
		return inspectReceipt(d, job.Serial, c, i)
	}
}
