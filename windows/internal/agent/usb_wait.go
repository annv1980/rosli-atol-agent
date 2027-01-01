package agent

import "time"

const (
	maxOpenRetries = 30
	bootPause      = 2 * time.Second
)

// Only retry initialization of a read job. Code 11 on Open at boot was
// transient on the test PC. It does not make a failed document retryable.
func waitForUSB(c Command, open func() string, pause func() bool) string {
	for attempt := 0; ; attempt++ {
		reason := open()
		switch c.Action {
		case "inventory", "state", "identify":
		default:
			return reason
		}
		switch reason {
		case "usb_open_2", "usb_open_4", "usb_open_11", "usb_open_107", "usb_open_241":
		default:
			return reason
		}
		if c.Request != nil || attempt >= maxOpenRetries {
			return reason
		}
		if c.Expires != nil && time.Until(*c.Expires) <= bootPause {
			return reason
		}
		if !pause() || c.Expires != nil && !c.Expires.After(time.Now()) {
			return reason
		}
	}
}
