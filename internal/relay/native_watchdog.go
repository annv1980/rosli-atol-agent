package relay

import "time"

// Only the disposable lab host may exit. There is no timer for opening,
// refunds, closure, inspection or reconciliation. A timeout is not evidence
// of failure or a reason to send another submit.
func (j nativeJob) saleTimer(mode string, exit func(int)) *time.Timer {
	if j.Index != 1 || j.Action != "submit" || j.Task == nil {
		return nil
	}
	switch mode {
	case "early":
		return time.AfterFunc(250*time.Millisecond, func() { exit(89) })
	case "during":
		return time.AfterFunc(2200*time.Millisecond, func() { exit(89) })
	case "usb", "power":
		return time.AfterFunc(90*time.Second, func() { exit(92) })
	}
	return nil
}
