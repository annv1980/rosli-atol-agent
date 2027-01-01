package agent

import (
	"testing"
	"time"
)

func TestBootWaitOnlyOpensReadJobs(t *testing.T) {
	for _, act := range []string{"state", "inventory", "identify", "recover", "submit", "test_print"} {
		c := Command{Action: act}
		calls := 0
		why := waitForUSB(c, func() string {
			calls++
			if calls <= 5 {
				return "usb_open_11"
			}
			return ""
		}, func() bool { return true })
		if act == "submit" || act == "test_print" || act == "recover" {
			if calls != 1 || why != "usb_open_11" {
				t.Fatal("retried a document or stalled on reconciliation")
			}
		} else if calls != 6 || why != "" {
			t.Fatal("read did not recover")
		}
	}
	for _, reason := range []string{"usb_open_11", "usb_open_3", "usb_settings_11", "driver_hash", "status_11", "usb_open_241"} {
		calls := 0
		why := waitForUSB(Command{Action: "state"}, func() string { calls++; return reason }, func() bool { return true })
		want := 1
		if reason == "usb_open_11" || reason == "usb_open_241" {
			want = 31
		}
		if calls != want || why != reason {
			t.Fatal(reason, calls)
		}
	}
	expiry := time.Now().Add(time.Second)
	waitForUSB(Command{Action: "inventory", Expires: &expiry}, func() string { return "usb_open_11" }, func() bool { t.Fatal("deadline"); return true })
}
