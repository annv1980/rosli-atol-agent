package windowsservice

import (
	"fmt"
	"time"
	"unsafe"

	"github.com/annv1980/rosli-atol-agent/windows/internal/agent"
	"golang.org/x/sys/windows"
	"golang.org/x/sys/windows/svc"
	"golang.org/x/sys/windows/svc/mgr"
)

// Proprietary controls are handled by the existing SCM service. A successful
// ControlService call alone never proves that the exchange loop is responsive.
const (
	Probe          svc.Cmd = 128
	Reconnect      svc.Cmd = 129
	prepareExit    svc.Cmd = 130
	abortExit      svc.Cmd = 131
	approveExit    svc.Cmd = 132
	exiting        svc.Cmd = 133
	responseWindow         = agent.IdleResponseWindow
)

func eventName(pid uint32, cmd svc.Cmd) *uint16 {
	name, _ := windows.UTF16PtrFromString(fmt.Sprintf("Global\\RosliAtolExample-%d-%d", pid, cmd))
	return name
}

// Creation is exclusive, including on a second installer. Only the elevated
// installer may authorize leaving the exchange loop. The service can only wait.
func createSignal(pid uint32, cmd svc.Cmd) (windows.Handle, error) {
	sid, _, _, err := windows.LookupSID("", "NT SERVICE\\"+Name)
	if err != nil {
		return 0, err
	}
	right := "0x20002" // READ_CONTROL | EVENT_MODIFY_STATE
	if cmd == approveExit || cmd == abortExit {
		right = "0x120000"
	} // READ_CONTROL | SYNCHRONIZE
	sd, err := windows.SecurityDescriptorFromString("O:BAD:P(A;;GA;;;SY)(A;;GA;;;BA)(A;;" + right + ";;;" + sid.String() + ")")
	if err != nil {
		return 0, err
	}
	sa := windows.SecurityAttributes{SecurityDescriptor: sd}
	sa.Length = uint32(unsafe.Sizeof(sa))
	event, err := windows.CreateEvent(&sa, 0, 0, eventName(pid, cmd))
	if err != nil && event != 0 {
		windows.CloseHandle(event)
		return 0, err
	}
	return event, err
}
func openSignal(cmd svc.Cmd) windows.Handle {
	access := uint32(windows.EVENT_MODIFY_STATE)
	if cmd == abortExit || cmd == approveExit {
		access = windows.SYNCHRONIZE
	}
	h, err := windows.OpenEvent(access|windows.READ_CONTROL, false, eventName(windows.GetCurrentProcessId(), cmd))
	if err != nil {
		return 0
	}
	sd, err := windows.GetSecurityInfo(h, windows.SE_KERNEL_OBJECT, windows.OWNER_SECURITY_INFORMATION)
	if err == nil {
		owner, _, e := sd.Owner()
		if e == nil && owner != nil && owner.IsWellKnown(windows.WinBuiltinAdministratorsSid) {
			return h
		}
	}
	windows.CloseHandle(h)
	return 0
}
func signalAndWait(s *mgr.Service, pid uint32, cmd svc.Cmd, event windows.Handle) bool {
	status, err := s.Query()
	if err != nil || pid == 0 || status.State != svc.Running || status.ProcessId != pid {
		return false
	}
	if _, err = s.Control(cmd); err != nil {
		return false
	}
	result, err := windows.WaitForSingleObject(event, uint32(responseWindow/time.Millisecond))
	return err == nil && result == windows.WAIT_OBJECT_0
}
func Request(s *mgr.Service, pid uint32, cmd svc.Cmd) bool {
	if cmd != Probe && cmd != Reconnect {
		return false
	}
	event, err := createSignal(pid, cmd)
	if err != nil {
		return false
	}
	defer windows.CloseHandle(event)
	return signalAndWait(s, pid, cmd, event)
}

func onControl(cmd svc.Cmd, requests agent.ServiceControls, finish func()) {
	if cmd != Probe && cmd != Reconnect && cmd != prepareExit {
		return
	}
	handle := func(reconnect func()) {
		event := openSignal(cmd)
		if event == 0 {
			return
		}
		defer windows.CloseHandle(event)
		switch cmd {
		case prepareExit:
			waitForConsent(event, finish)
			return
		case Reconnect:
			reconnect()
		}
		_ = windows.SetEvent(event)
	}
	if cmd == prepareExit {
		agent.QueueIdle(requests.Idle, handle)
	} else {
		requests.QueueLink(handle)
	}
}
