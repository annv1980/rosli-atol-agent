package agent

import (
	"bufio"
	"context"
	"encoding/json"
	"io"
)

// Local child frames are never accepted from the equipment exchange.
type childMode string

const (
	awaitState    childMode = "state"
	awaitDocument childMode = "document"
	watchPaper    childMode = "paper"
)

type childReply struct {
	Reply    Reply
	Next     childMode      `json:",omitempty"`
	Progress *printProgress `json:",omitempty"`
}

func readWork(reader *bufio.Scanner) (work, bool) {
	var job work
	ok := reader.Scan() && decode(reader.Bytes(), &job) == nil && serial.MatchString(job.Serial)
	return job, ok
}

func (j Journal) serveDriver(ctx context.Context, job work, d printingDevice, reader *bufio.Scanner, output io.Writer) {
	encoder := json.NewEncoder(output)
	bound := Access{Serial: job.Serial, Device: job.Command.Device}
	for ctx.Err() == nil {
		paired := job.Command.DocumentID != ""
		if paired {
			var ok bool
			job, ok = j.prepareDocument(ctx, job, d, reader, encoder)
			if !ok {
				return
			}
		}
		r := j.runJob(ctx, job, d)
		if watch := j.watchOriginal(ctx, job, d, r); watch != nil {
			job = work{}
			serveOriginal(ctx, bound.Device, watch, r, d, reader, encoder)
			return
		}
		if !paired || !completedDocument(job.Command, r) {
			_ = encoder.Encode(childReply{Reply: r})
			return
		}
		// The driver stays open on this OS thread. The next frame must be a
		// fresh read, never another write, a replay or a paper continuation.
		if encoder.Encode(childReply{Reply: r, Next: awaitState}) != nil {
			return
		}
		job = work{}
		next, ok := readWork(reader)
		if !ok || !sessionRead(next, bound) {
			return
		}
		job = next
	}
}

func serveOriginal(ctx context.Context, device string, watch *originalPrint, r Reply, d printingDevice, reader *bufio.Scanner, encoder *json.Encoder) {
	if encoder.Encode(childReply{Reply: r, Next: watchPaper, Progress: watch.progress()}) != nil {
		return
	}
	for ctx.Err() == nil {
		next, ok := readWork(reader)
		if !ok || next.Serial != watch.proof.Position.Serial || next.Command.Device != device {
			return
		}
		c := next.Command
		if c.Request != nil || c.Guard != nil || c.Correction != nil {
			return
		}
		keep := true
		switch c.Action {
		case "paper":
			if c.ID != watch.intent.ID || next.Check == nil || *next.Check != watch.intent {
				return
			}
			r, keep = watch.observe(ctx)
		case "state", "inventory":
			if next.Check != nil || !c.validate(Access{Device: device, Serial: next.Serial}) {
				return
			}
			r = perform(d, next.Serial, c)
			if blocked, known := r.registerBlocked(); c.Action == "state" && known && !blocked {
				// The next operation found an idle device. A document which
				// appears after this point cannot authorize a continuation.
				watch.observedIdle = true
			}
		default:
			return
		}
		msg := childReply{Reply: r, Progress: watch.progress()}
		if keep {
			msg.Next = watchPaper
		}
		if encoder.Encode(msg) != nil || !keep {
			return
		}
	}
}

func usbReader(r io.Reader) *bufio.Scanner {
	reader := bufio.NewScanner(r)
	reader.Buffer(nil, maxExchange+1)
	return reader
}

func (s *childSlot) attach(id string, in io.WriteCloser, out io.Reader, done func() error) {
	reader := usbReader(out)
	s.id = id
	s.close = func() error { _ = in.Close(); return done() }
	s.exchange = func(job work) (childReply, bool) {
		var msg childReply
		raw, err := json.Marshal(job)
		if err != nil || len(raw) > maxExchange {
			return msg, false
		}
		if _, err = in.Write(append(raw, '\n')); err != nil || !reader.Scan() || decode(reader.Bytes(), &msg) != nil {
			return msg, false
		}
		return msg, true
	}
}
