package windowsservice

import (
	"context"
	"errors"
	"os"
	"time"

	"golang.org/x/sys/windows"
)

// Cross-process locks are beyond the end of the installed executable. No
// data, permissions, service configuration or journal files are changed.
// Each --usb child owns an independent lease until its driver has closed.
const (
	workByte = 1<<30 + iota
	serviceByte
	usbByte
)

func byteLock(f *os.File, offset uint32, exclusive bool) error {
	flags := uint32(windows.LOCKFILE_FAIL_IMMEDIATELY)
	if exclusive {
		flags |= windows.LOCKFILE_EXCLUSIVE_LOCK
	}
	return windows.LockFileEx(windows.Handle(f.Fd()), flags, 0, 1, 0, &windows.Overlapped{Offset: offset})
}

func ExcludeWork(path string) (func(), error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	if err = byteLock(f, workByte, true); err != nil {
		f.Close()
		return nil, err
	}
	return func() { f.Close() }, nil
}

type Activity struct {
	file  *os.File
	busy  bool
	admit func(context.Context) bool
}

func OpenActivity(path string, child bool, admit func(context.Context) bool) (*Activity, error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	role := uint32(serviceByte)
	if child {
		role = usbByte
	}
	if err = byteLock(f, role, true); err != nil {
		f.Close()
		return nil, err
	}
	a := &Activity{file: f, admit: admit}
	if child {
		if err = byteLock(f, workByte, false); err != nil {
			f.Close()
			return nil, err
		}
		a.busy = true
	}
	return a, nil
}

func (a *Activity) Close() { a.file.Close() }

// Acquire before a poll can reserve work. A Windows auto-start may already
// exist, but cannot obtain work until the prior process has actually exited.
func (a *Activity) Begin(ctx context.Context) bool {
	for ctx.Err() == nil {
		if a.busy {
			return true
		}
		err := byteLock(a.file, workByte, false)
		if err == nil {
			a.busy = true
			if a.admit == nil || a.admit(ctx) {
				return true
			}
			a.Idle()
			return false
		}
		if !errors.Is(err, windows.ERROR_LOCK_VIOLATION) {
			return false
		}
		select {
		case <-ctx.Done():
			return false
		case <-time.After(100 * time.Millisecond):
		}
	}
	return false
}

func (a *Activity) Idle() {
	if a.busy && windows.UnlockFileEx(windows.Handle(a.file.Fd()), 0, 1, 0, &windows.Overlapped{Offset: workByte}) == nil {
		a.busy = false
	}
}
