package agent

import (
	"context"
	"time"
)

// ServiceControls keeps cooperative exit separate from link recovery.
// The SCM handler is the only sender. Only the exchange loop acknowledges.
type ServiceControls struct {
	Activity WorkActivity
	Idle     chan IdleRequest
	link     chan linkRequest
}

type linkRequest struct {
	deadline time.Time
	apply    IdleRequest
}

func NewServiceControls() ServiceControls {
	return ServiceControls{Idle: make(chan IdleRequest, 1), link: make(chan linkRequest, 1)}
}

// A timed-out helper must not occupy the only slot after the worker resumes.
// A live request retains its place. There is only one SCM producer.
func (c ServiceControls) QueueLink(apply IdleRequest) {
	now := time.Now()
	req := linkRequest{now.Add(IdleResponseWindow), apply}
	select {
	case pending := <-c.link:
		if now.Before(pending.deadline) {
			req = pending
		}
	default:
	}
	select {
	case c.link <- req:
	default:
	}
}

func (r linkRequest) run(ctx context.Context, renew func()) {
	if ctx.Err() == nil && time.Now().Before(r.deadline) {
		r.apply(renew)
	}
}
