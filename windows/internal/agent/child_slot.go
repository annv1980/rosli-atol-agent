package agent

import (
	"context"
	"time"
)

// One owner per Cloud.Run loop. A dedicated driver may wait for a fresh
// state read, a single matching document, or the original paper watch.
// No other frame can keep a child alive.
type childSlot struct {
	id       string
	standby  *Access
	prepared *documentSession
	rearm    func() bool
	progress *printProgress
	exchange func(work) (childReply, bool)
	close    func() error
}
type childSlotKey struct{}

func (s *childSlot) release() bool {
	ok := s.close == nil || s.close() == nil
	*s = childSlot{}
	return ok
}

func (s *childSlot) watchdog(cancel func()) *time.Timer {
	const limit = 2 * time.Minute
	timer := time.AfterFunc(limit, cancel)
	s.rearm = func() bool {
		if !timer.Stop() {
			return false
		}
		timer.Reset(limit)
		return true
	}
	return timer
}

func (s *childSlot) renew() bool {
	return s.rearm == nil || s.rearm()
}

// Only a fresh paired read and its confirmed, journaled answer may skip
// the wait. The next operation cannot start an unbounded chain of polls.
func (s *childSlot) immediate(previous *documentSession, r Reply, expedited bool) bool {
	if !expedited && s.prepared != nil && r.ID == s.id {
		return true
	}
	return previous != nil && s.standby != nil && r.ID == previous.id && r.Data["uuid"] == r.ID &&
		r.Error == "" && r.Stop == "" && r.JournalError == 0 && !r.isPrintNotice()
}

func releaseStandby(ctx context.Context) {
	if s, _ := ctx.Value(childSlotKey{}).(*childSlot); s != nil && s.standby != nil {
		s.release()
	}
}

// A missing successor must release its reserved session. Keep an unused
// driver only while authenticated polls keep the service responsive.
func (s *childSlot) afterExchange(previous *documentSession, status int, pending []Reply) {
	if previous != nil && previous == s.prepared {
		s.release()
		return
	}
	if s.standby != nil && (status != 200 || len(pending) > 0 && (pending[0].Error != "" || pending[0].Stop != "") || !s.renew()) {
		s.release()
	}
}

// An expired pipe can only be replaced transparently for a read.
// A paper job might already have consumed its single durable reservation.
func (s *childSlot) resume(job work) (Reply, bool) {
	c := job.Command
	switch {
	case s.standby != nil:
		if !sessionRead(job, *s.standby) || !s.renew() {
			return Reply{}, false
		}
		s.standby, s.id = nil, c.ID
	case s.prepared != nil:
		if !s.prepared.matches(job) {
			return Reply{}, false
		}
		if !s.renew() {
			s.release()
			return Reply{ID: c.ID, Error: "unavailable"}, true
		}
		s.id = c.ID
		// Once sent, even a lost pipe is a final attempt for this document.
		return s.send(job), true
	default:
		if s.exchange == nil || c.Request != nil || !(c.Action == "inventory" || c.Action == "state" || c.Action == "paper" && c.ID == s.id) {
			return Reply{}, false
		}
	}
	r := s.send(job)
	return r, c.Action == "paper" || s.exchange != nil || r.Error != "unavailable"
}

func (s *childSlot) send(job work) Reply {
	msg, ok := s.exchange(job)
	paired := s.prepared != nil
	s.prepared, s.progress = nil, msg.Progress
	if ok && msg.Reply.ID == job.Command.ID {
		switch msg.Next {
		case "":
			if s.release() {
				return msg.Reply
			}
		case awaitDocument:
			if s.id == job.Command.ID && msg.Progress == nil {
				s.prepared = sessionFor(job, msg.Reply)
				if s.prepared != nil {
					return msg.Reply
				}
			}
		case awaitState:
			if paired && msg.Progress == nil && msg.Reply.Data["uuid"] == s.id && msg.Reply.Error == "" {
				s.standby = &Access{Serial: job.Serial, Device: job.Command.Device}
				s.id = ""
				return msg.Reply
			}
		case watchPaper:
			return msg.Reply
		}
	}
	s.release()
	if job.Command.Request != nil {
		return unknown(job.Command.ID)
	}
	return Reply{ID: job.Command.ID, Error: "unavailable"}
}
