package agent

import (
	"encoding/json"
	"net/http"
	"strings"
	"testing"
	"time"
)

func TestSetupCanOnlyReadTheMatchingPOSResult(t *testing.T) {
	a := sampleAccess()
	c := NewCloud()
	for _, tc := range []struct {
		name, serial              string
		ready, failed, want, stop bool
	}{
		{"pending", a.Serial, false, false, false, false},
		{"ready", a.Serial, true, false, true, false},
		{"unknown", "1", true, false, false, true},
		{"failed", a.Serial, true, true, false, true},
	} {
		action := "check_pos"
		if tc.name == "pending" {
			action = "resume_pos"
		}
		c.client.Transport = transport(func(r *http.Request) (*http.Response, error) {
			var in object
			if r.URL.String() != api+"installations/"+a.ID+"/access" || json.NewDecoder(r.Body).Decode(&in) != nil ||
				in["secret"] != a.Secret || in["service_action"] != action || in["service_key_hash"] == a.Token ||
				in["serial_number"] != a.Serial || in["complete"] != true {
				t.Fatal("wrong request")
			}
			raw, _ := json.Marshal(object{"public_id": a.Public, "service_serial": tc.serial, "completed": tc.ready, "failed": tc.failed, "wait_seconds": 173})
			return response(200, string(raw))
		})
		if ready, failed, wait := c.CheckPOS(t.Context(), a, action == "resume_pos"); ready != tc.want || failed != tc.stop || tc.name == "pending" && wait != 173*time.Second {
			t.Error(tc.name)
		}
	}
	c.client.Transport = transport(func(r *http.Request) (*http.Response, error) {
		var in object
		if json.NewDecoder(r.Body).Decode(&in) != nil || in["setup_info"] != true || strings.Contains(r.URL.Path, "/exchange") {
			t.Fatal("unexpected service poll")
		}
		raw, _ := json.Marshal(object{"public_id": a.Public, "serial_number": a.Serial, "device_id": a.Device, "automatic": true, "installed": true})
		return response(200, string(raw))
	})
	if target, ok := c.ReadSetup(t.Context(), a.ID, a.Secret); !ok || !target.Automatic || !target.Installed || target.Restore {
		t.Fatal("missing installation scope")
	}
}
