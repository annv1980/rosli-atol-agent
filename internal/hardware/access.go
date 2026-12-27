// Package hardware handles temporary access for the Windows test builds.
package hardware

import (
	"regexp"
)

const (
	AccessFile = "access.dpapi"
	ResultFile = "probe.json"
)

type Access struct {
	Username, Password, Serial string
	Session                    *SessionTicket `json:",omitempty"`
}

const ServiceName = "RosliAtolLab"

var labSerial = regexp.MustCompile("^[0-9]{1,30}$")

func (a Access) Valid() bool {
	return a.Session != nil && a.Session.nativeTrial() && labSerial.MatchString(a.Serial) && a.Username == "" && a.Password == ""
}
