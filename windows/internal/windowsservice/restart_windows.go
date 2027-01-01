package windowsservice

import (
	"context"
	"os"
	"time"

	"github.com/annv1980/rosli-atol-agent/windows/internal/agent"
	"golang.org/x/sys/windows"
	"golang.org/x/sys/windows/svc"
)

const (
	heartbeat svc.Cmd = 134 + iota
	checked
	disputed
	unavailable
)

// A local control heartbeat works even if the exchange worker cannot use
// the network. A timeout on the website or a failed SCM call is insufficient.
func pulse() {
	if event := openSignal(heartbeat); event != 0 {
		defer windows.CloseHandle(event)
		_ = windows.SetEvent(event)
	}
}

func Watch(pid uint32) (func() bool, func(), error) {
	h, err := createSignal(pid, heartbeat)
	if err != nil {
		return nil, nil, err
	}
	silent := true
	stillSilent := func() bool {
		state, err := windows.WaitForSingleObject(h, 0)
		silent = silent && err == nil && state == uint32(windows.WAIT_TIMEOUT)
		return silent
	}
	return stillSilent, func() { windows.CloseHandle(h) }, nil
}

// Only the elevated helper creates/removes this durable request. After a
// crash the service waits for a new check, never bypassing the old request.
func AwaitCheck(ctx context.Context, dir string, a agent.Access, j agent.Journal) bool {
	for ctx.Err() == nil {
		request, err := agent.LoadRestart(dir, a)
		if os.IsNotExist(err) {
			return true
		}
		if err != nil {
			return false
		}
		checkPending(ctx, a, j, request)
		select {
		case <-ctx.Done():
			return false
		case <-time.After(200 * time.Millisecond):
		}
	}
	return false
}

func checkPending(ctx context.Context, a agent.Access, j agent.Journal, request agent.RestartRequest) {
	// The helper creates the success event last. Hold these very handles
	// across the read, so a response cannot transfer to another helper.
	ok := openSignal(checked)
	if ok == 0 {
		return
	}
	defer windows.CloseHandle(ok)
	unknown := openSignal(disputed)
	if unknown == 0 {
		return
	}
	defer windows.CloseHandle(unknown)
	fail := openSignal(unavailable)
	if fail == 0 {
		return
	}
	defer windows.CloseHandle(fail)
	connected, verified := agent.NewCloud().CheckRestart(ctx, a, j, request.ID, request.Receipt, agent.Invoke)
	event := fail
	if connected && verified {
		event = ok
	} else if connected && request.Receipt != "" {
		event = unknown
	}
	_ = windows.SetEvent(event)
}

// A running PID is never a successful check.
func WaitCheck(pid uint32) (connected, verified bool) {
	var handles []windows.Handle
	for _, cmd := range []svc.Cmd{unavailable, disputed, checked} {
		h, err := createSignal(pid, cmd)
		if err != nil {
			return false, false
		}
		defer windows.CloseHandle(h)
		handles = append(handles, h)
	}
	result, err := windows.WaitForMultipleObjects(handles, false, 95000)
	if err != nil {
		return false, false
	}
	return result == windows.WAIT_OBJECT_0+1 || result == windows.WAIT_OBJECT_0+2, result == windows.WAIT_OBJECT_0+2
}
