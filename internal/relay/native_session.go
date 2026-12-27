package relay

import (
	"context"
	"crypto/x509"
	"os"
	"time"
)

type nativeSession struct {
	*nativeLedger
	mode, serial     string
	invoke           func(nativeJob, func(nativeAnswer) bool) nativeAnswer
	exit             func(int)
	waitReconnect    func() bool
	awaitingCloseAck bool
	err              string
}

func (s *nativeSession) save(step, id string, a nativeAnswer) bool {
	if s.err == "" && !s.append(step, id, a) {
		s.err = "ledger"
	}
	return s.err == ""
}

func (s *nativeSession) stop(a nativeAnswer) {
	if s.save("stop", s.pending, a) {
		s.err = a.Error
	}
}

func (s *nativeSession) check() object {
	a := s.invoke(nativeJob{Action: "inspect", Index: s.index, Base: s.base, Shift: s.shift}, nil)
	if a.Error != "" {
		s.stop(a)
		return nil
	}
	if s.awaitingCloseAck && !s.save("complete", "", a) {
		return nil
	}
	if s.base == 0 && !s.save("verified", "", a) {
		return nil
	}
	return a.Data
}

func (s *nativeSession) runDocument(cmd command) bool {
	j := nativeJob{Action: "recover", ID: cmd.ID, Index: s.index, Base: s.base, Shift: s.shift}
	if cmd.Action == "submit" {
		j.Action, j.Task = "submit", &cmd
		if s.stopped || s.pending != "" || trainingDocument(cmd, s.index, "") == nil || !s.save("intent", cmd.ID, nativeAnswer{}) {
			return false
		}
	} else if s.pending != cmd.ID || !s.save("recover", cmd.ID, nativeAnswer{}) {
		return false
	}
	a := s.invokeDocument(j, func(event nativeAnswer) bool {
		if !s.save(event.Event, cmd.ID, event) {
			return false
		}
		if j.Index == 1 && event.Event == "calling" && s.mode == "service" {
			time.Sleep(150 * time.Millisecond)
			s.exit(86)
		}
		return true
	})
	if j.Action == "submit" && j.Index == 1 && s.linkTrial() && s.callInterrupted(a.Error) {
		return s.save("link_lost", cmd.ID, a)
	}
	if a.Error == "disconnected" && j.Action == "submit" && j.Index == 1 {
		// A lost child may only trigger an FN read for the original ID.
		a.Error = ""
		return s.save("detached", cmd.ID, a)
	}
	if a.Error != "" {
		s.stop(a)
		return false
	}
	if !s.save("proof", cmd.ID, a) {
		return false
	}
	if j.Index == 1 && s.mode == "saved" && j.Action == "submit" {
		s.exit(88)
	}
	return true
}

func (s *nativeSession) response(c command) object {
	if c.Device != benchDevice || !uuidPattern.MatchString(c.ID) || c.Guard != nil || c.Serial != "" && c.Serial != s.serial ||
		c.Expires != nil && !c.Expires.After(time.Now()) || c.Action != "submit" && c.Request != nil {
		return nil
	}
	switch c.Action {
	case "inventory", "state":
		if s.pending != "" || s.index >= 4 {
			return nil
		}
		data := s.check()
		if data != nil && c.Action == "inventory" {
			return object{"deviceId": benchDevice, "device": data["device"], "deviceInfo": data["deviceInfo"]}
		}
		return data
	case "submit":
		if !s.runDocument(c) {
			return nil
		}
		return object{"uuid": c.ID, "results": []object{{"status": "wait"}}}
	case "result":
		if c.ID == s.pending && !s.runDocument(c) {
			return nil
		}
		if s.pending != "" || s.index < 1 || c.ID != s.ids[s.index-1] {
			return nil
		}
		s.awaitingCloseAck = s.index == 4
		return object{"uuid": c.ID, "results": []object{s.proofs[s.index-1]}}
	}
	return nil
}

func (s *nativeSession) process(r *relay, commands []command) {
	r.pending = []reply{}
	if len(commands) == 0 {
		if s.awaitingCloseAck {
			s.check()
		}
		return
	}
	// Even after closing, Rosli may ask again for the same saved result.
	// At index 4 response rejects all other commands without calling the DLL.
	if len(commands) == 1 {
		c := commands[0]
		if data := s.response(c); data != nil && s.err == "" {
			r.pending = []reply{{ID: c.ID, Data: data}}
			return
		}
	}
	if s.err == "" {
		s.stop(nativeAnswer{Error: "unexpected_command"})
	}
}

func (s *nativeSession) run(ctx context.Context, conn Connection, roots *x509.CertPool) {
	s.waitReconnect = func() bool {
		select {
		case <-ctx.Done():
			return false
		case <-time.After(2 * time.Second):
			return ctx.Err() == nil
		}
	}
	if s.stopped {
		return
	}
	if s.base == 0 {
		if s.check() == nil {
			return
		}
	} else if !s.save("resume", s.pending, nativeAnswer{}) {
		return
	}
	if s.mode == "probe" {
		return
	}
	r := newTrainingRelay(conn, roots)
	defer r.http.CloseIdleConnections()
	for ctx.Err() == nil && !s.stopped && s.err == "" {
		if !r.exchangeWith(ctx, func(ctx context.Context, list []command) {
			if ctx.Err() == nil {
				s.process(r, list)
			}
		}) {
			s.stop(nativeAnswer{Error: "exchange_rejected"})
			return
		}
		if s.stopped || s.err != "" {
			return
		}
		select {
		case <-ctx.Done():
		case <-time.After(time.Second):
		}
	}
	if !s.stopped && s.err == "" {
		s.stop(nativeAnswer{Error: "session_ended"})
	}
}

func nativeSupervisor(file *os.File, trial, mode, serial string) *nativeSession {
	l, _ := readNativeLedger(file, trial)
	if l == nil {
		return nil
	}
	return &nativeSession{nativeLedger: l, mode: mode, serial: serial, exit: os.Exit}
}
