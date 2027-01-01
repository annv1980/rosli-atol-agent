package agent

import "time"

// Only the device inspection carries the serial on a state command. A fiscal
// preflight, a test print and the journal must not wait for an OFD query.
type ofdReader interface {
	ofdStatus() object
}

func addOFDStatus(d driver, c Command, serial string, state object) {
	if c.Action != "state" || c.Serial == "" || c.Serial != serial || c.Request != nil ||
		c.Expires == nil || !time.Now().Before(*c.Expires) {
		return
	}
	reg, _ := state["registration"].(object)
	device, _ := reg["device"].(object)
	queue, _ := state["queueStatus"].(object)
	reader, ok := d.(ofdReader)
	if !ok || device["offlineMode"] != false || queue["isBlocked"] != false {
		return
	}
	if status := reader.ofdStatus(); status != nil {
		state["ofdStatus"] = status
	}
}

// Both clock readings belong to this KKT. Never calculate an age from the
// cashier's computer, the browser clock, or the server's receipt time.
func ofdFields(count, number uint, first, observed time.Time) object {
	status := object{"pending": count}
	if count == 0 {
		return status
	}
	if number > 0 {
		status["firstNumber"] = number
	}
	if first.Year() >= 2000 && first.Year() <= 2099 {
		status["firstAt"] = first.Format("2006-01-02T15:04:05")
		if !observed.Before(first) && observed.Year() <= 2099 {
			status["observedAt"] = observed.Format("2006-01-02T15:04:05")
		}
	}
	return status
}
