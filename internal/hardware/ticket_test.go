package hardware

import (
	"encoding/json"
	"encoding/pem"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

func TestSessionOnlyUsesOneExplicitPrivatePeer(t *testing.T) {
	server := httptest.NewTLSServer(nil)
	defer server.Close()
	cert := pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: server.Certificate().Raw})
	s := SessionTicket{Host: "192.168.10.2", PublicID: "11111111-2222-4333-8444-555555555555", FNTag: strings.Repeat("a", 64), Token: strings.Repeat("b", 64), Certificate: string(cert), Expires: time.Now().Unix() + 450}
	parseNative := func(s SessionTicket) bool {
		b, _ := json.Marshal(Access{Serial: "1234", Session: &s})
		a, e := ReadNativeTicket(strings.NewReader(string(b)))
		return e == nil && a.Valid() && a.Username == "" && a.Password == ""
	}
	if parseNative(s) {
		t.Fatal("WebRequests grant accepted by USB")
	}
	for _, name := range []string{"smooth", "link", "service", "after", "saved", "during", "early", "probe", "usb", "power"} {
		n := s
		n.Native = name
		if !parseNative(n) {
			t.Fatal("transport mismatch", name)
		}
		n.Driver = true
		if parseNative(n) {
			t.Fatal("mixed grant")
		}
	}
	invalidMode := s
	invalidMode.Native = "other"
	if parseNative(invalidMode) {
		t.Fatal("unknown mode")
	}
	s.Native = "smooth"
	mixed := s
	mixed.Driver, mixed.Recovery = true, true
	if parseNative(mixed) {
		t.Fatal("cannot combine a service crash with a driver crash")
	}
	for _, host := range []string{"127.0.0.1", "169.254.169.254", "example.com", "198.51.100.1", "192.168.10.2:5555", "192.168.10.2/path", "::1"} {
		invalid := s
		invalid.Host = host
		if parseNative(invalid) {
			t.Fatal("unexpected address", host)
		}
	}
	for _, change := range []string{"expires", "lifetime", "token", "tag", "id", "root"} {
		invalid := s
		switch change {
		case "expires":
			invalid.Expires = time.Now().Unix() - 1
		case "lifetime":
			invalid.Expires += 3600
		case "token":
			invalid.Token = "abc"
		case "tag":
			invalid.FNTag = ""
		case "id":
			invalid.PublicID += "/other"
		case "root":
			invalid.Certificate = ""
		}
		if parseNative(invalid) {
			t.Fatal(change)
		}
	}
}
