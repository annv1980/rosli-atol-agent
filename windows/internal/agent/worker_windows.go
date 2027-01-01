package agent

import (
	"context"
	"encoding/json"
	"os"
	"os/exec"
	"runtime"
	"time"
)

// The interactive setup can only read identity. Never accept a document,
// secret or driver configuration from setup arguments.
func Identify(expected string) (string, string) {
	return usbIdentity(expected, true)
}

// Only the already bound service can resolve an interrupted receipt.
// Its recovery setup reads the USB serial without acting on a document.
func RecoveryIdentity(expected string) (string, string) {
	if !serial.MatchString(expected) {
		return "", "wrong_device"
	}
	return usbIdentity(expected, false)
}

func usbIdentity(expected string, requireClosed bool) (string, string) {
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	d, reason := openUSB()
	if d == nil {
		return "", reason
	}
	defer d.close()
	data, reason := readDevice(d, expected, "", false)
	if reason != "" {
		return "", reason
	}
	if requireClosed && !d.receiptClosed() {
		return "", "receipt_state"
	}
	return data["deviceInfo"].(object)["serial"].(string), ""
}

func Child(j Journal) {
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	reader := usbReader(os.Stdin)
	job, ok := readWork(reader)
	if !ok {
		return
	}
	var d *usbDriver
	waitForUSB(job.Command, func() string {
		var reason string
		d, reason = openUSB()
		return reason
	}, func() bool { time.Sleep(bootPause); return true })
	if d == nil {
		json.NewEncoder(os.Stdout).Encode(childReply{Reply: Reply{ID: job.Command.ID, Error: "unavailable"}})
		return
	}
	defer d.close()
	j.serveDriver(context.Background(), job, d, reader, os.Stdout)
}

// A dedicated USB child accepts a new operation only through its state
// read. A failed submission cannot be retried. Only the parent uses HTTP.
func Invoke(ctx context.Context, serial string, c Command) Reply {
	fail := Reply{ID: c.ID, Error: "unavailable"}
	job := work{serial, c, c.check}
	slot, _ := ctx.Value(childSlotKey{}).(*childSlot)
	if slot == nil {
		slot = &childSlot{}
		defer slot.release()
	}
	if r, ok := slot.resume(job); ok {
		return r
	}
	slot.release()
	exe, err := os.Executable()
	if err != nil {
		return fail
	}
	child, cancel := context.WithCancel(ctx)
	cmd := exec.CommandContext(child, exe, "--usb")
	input, err := cmd.StdinPipe()
	if err != nil {
		cancel()
		return fail
	}
	output, err := cmd.StdoutPipe()
	if err != nil || cmd.Start() != nil {
		_ = input.Close()
		if output != nil {
			_ = output.Close()
		}
		cancel()
		return fail
	}
	timer := slot.watchdog(cancel)
	slot.attach(c.ID, input, output, func() error {
		defer cancel()
		defer timer.Stop()
		return cmd.Wait()
	})
	return slot.send(job)
}
