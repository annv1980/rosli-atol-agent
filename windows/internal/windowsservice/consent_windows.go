package windowsservice

import (
	"golang.org/x/sys/windows"
	"golang.org/x/sys/windows/svc"
	"golang.org/x/sys/windows/svc/mgr"
	"time"
)

// Called synchronously by the empty poll. No USB work, reply delivery or
// printing can be in flight here. Silence or timeout simply resumes polling.
func waitForConsent(ready windows.Handle, finish func()) {
	abort := openSignal(abortExit)
	if abort == 0 {
		return
	}
	defer windows.CloseHandle(abort)
	approve := openSignal(approveExit)
	if approve == 0 {
		return
	}
	defer windows.CloseHandle(approve)
	accepted := openSignal(exiting)
	if accepted == 0 {
		return
	}
	defer windows.CloseHandle(accepted)
	if windows.SetEvent(ready) != nil {
		return
	}
	choice, err := windows.WaitForMultipleObjects([]windows.Handle{abort, approve}, false, 12000)
	if err == nil && choice == windows.WAIT_OBJECT_0+1 {
		finish()
		_ = windows.SetEvent(accepted)
	}
}

// PauseIdle never approves an exit. The caller must take the exclusive
// work lock while paused to keep USB reserved after polling resumes.
func PauseIdle(s *mgr.Service, pid uint32, take func()) {
	withIdle(s, pid, func(signals map[svc.Cmd]windows.Handle) bool {
		defer windows.SetEvent(signals[abortExit])
		take()
		return true
	})
}

// FinishIdle can only request a cooperative exit. It never uses SCM Stop,
// terminates processes or changes the Windows recovery policy.
func FinishIdle(s *mgr.Service, pid uint32, allow func() bool) bool {
	return withIdle(s, pid, func(signals map[svc.Cmd]windows.Handle) bool {
		if !allow() {
			_ = windows.SetEvent(signals[abortExit])
			return false
		}
		return confirmExit(s, pid, signals)
	})
}

func withIdle(s *mgr.Service, pid uint32, ready func(map[svc.Cmd]windows.Handle) bool) bool {
	signals := map[svc.Cmd]windows.Handle{}
	for _, cmd := range []svc.Cmd{prepareExit, abortExit, approveExit, exiting} {
		event, err := createSignal(pid, cmd)
		if err != nil {
			return false
		}
		defer windows.CloseHandle(event)
		signals[cmd] = event
	}
	if !signalAndWait(s, pid, prepareExit, signals[prepareExit]) {
		_ = windows.SetEvent(signals[abortExit])
		return false
	}
	return ready(signals)
}

func confirmExit(s *mgr.Service, pid uint32, signals map[svc.Cmd]windows.Handle) bool {
	if windows.SetEvent(signals[approveExit]) != nil {
		return false
	}
	result, err := windows.WaitForSingleObject(signals[exiting], uint32(responseWindow/time.Millisecond))
	if err != nil || result != windows.WAIT_OBJECT_0 {
		return false
	}
	until := time.Now().Add(responseWindow)
	for time.Now().Before(until) {
		state, err := s.Query()
		if err != nil {
			return false
		}
		if state.State == svc.Stopped {
			return true
		}
		if state.State != svc.StopPending && (state.State != svc.Running || state.ProcessId != pid) {
			return false
		}
		time.Sleep(100 * time.Millisecond)
	}
	return false
}
