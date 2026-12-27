package hardware

import (
	"crypto/x509"
	"encoding/json"
	"errors"
	"io"
	"net/netip"
	"regexp"
	"time"
)

// The ticket is delivered on stdin, never through an argument, URL or log.
// Only an IPv4 LAN host is configurable, never a URL, task or driver.
type SessionTicket struct {
	PublicID, Token, FNTag, Certificate, Host string
	Expires                                   int64
	Recovery                                  bool   `json:",omitempty"`
	Driver                                    bool   `json:",omitempty"`
	Native                                    string `json:",omitempty"`
}

var (
	hex64     = regexp.MustCompile(`^[0-9a-f]{64}$`)
	sessionID = regexp.MustCompile(`^[0-9a-f]{8}(-[0-9a-f]{4}){3}-[0-9a-f]{12}$`)
)

func (s *SessionTicket) Roots(now time.Time) *x509.CertPool {
	if s != nil && s.Native != "" && (s.Driver || s.Recovery || !s.nativeTrial()) {
		return nil
	}
	if s == nil || (s.Recovery && s.Driver) || !sessionID.MatchString(s.PublicID) || !hex64.MatchString(s.Token) || !hex64.MatchString(s.FNTag) ||
		s.Expires <= now.Unix() || s.Expires > now.Add(15*time.Minute).Unix() {
		return nil
	}
	host, err := netip.ParseAddr(s.Host)
	if err != nil || !host.Is4() || !host.IsPrivate() {
		return nil
	}
	roots := x509.NewCertPool()
	if !roots.AppendCertsFromPEM([]byte(s.Certificate)) || len(roots.Subjects()) != 1 {
		return nil
	}
	return roots
}

func (s *SessionTicket) nativeTrial() bool {
	switch s.Native {
	case "probe", "smooth", "link", "service", "after", "during", "early", "saved", "usb", "power":
		return !s.Driver && !s.Recovery
	}
	return false
}

func ReadNativeTicket(input io.Reader) (Access, error) {
	var grant Access
	raw, err := io.ReadAll(io.LimitReader(input, 8193))
	defer clear(raw)
	if err != nil || len(raw) > 8192 || json.Unmarshal(raw, &grant) != nil || !grant.Valid() || grant.Session.Roots(time.Now()) == nil {
		return Access{}, errors.New("invalid or expired bench ticket")
	}
	return grant, nil
}
