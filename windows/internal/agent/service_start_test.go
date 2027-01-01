package agent

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"net/http"
	"strings"
	"testing"
)

func TestStartPermissionIsNotASuccessfulBindOrAnExchange(t *testing.T) {
	saved := sampleAccess()
	id := "21111111-2222-4333-8444-555555555555"
	secret := strings.Repeat("e", 64)
	for _, mode := range []string{"allowed", "ordinary binding", "wrong register", "lost reply"} {
		cloud := NewCloud()
		calls := 0
		cloud.client.Transport = transport(func(r *http.Request) (*http.Response, error) {
			calls++
			var body object
			if r.URL.String() != api+"installations/"+id+"/access" || r.Method != "POST" || json.NewDecoder(r.Body).Decode(&body) != nil ||
				len(body) != 5 || body["secret"] != secret || body["service_key_hash"] != fmt.Sprintf("%x", sha256.Sum256([]byte(saved.Token))) ||
				body["serial_number"] != saved.Serial || body["service_version"] != Version || body["complete"] != true {
				t.Fatal("unexpected access request")
			}
			proof := object{"public_id": saved.Public, "service_serial": saved.Serial, "start_allowed": true}
			switch mode {
			case "lost reply":
				return response(503, "")
			case "ordinary binding":
				delete(proof, "start_allowed")
				proof["completed"] = true
			case "wrong register":
				proof["service_serial"] = "999999999999"
			}
			data, _ := json.Marshal(proof)
			return response(200, string(data))
		})
		if cloud.AllowStart(context.Background(), id, secret, saved) != (mode == "allowed") || calls != 1 {
			t.Errorf("unexpected grant result for %s", mode)
		}
	}
}

func TestRecoveryGrantCannotBeUsedForBinding(t *testing.T) {
	saved := sampleAccess()
	cloud := NewCloud()
	reads := 0
	cloud.client.Transport = transport(func(r *http.Request) (*http.Response, error) {
		if strings.HasSuffix(r.URL.Path, "/exchange") {
			return response(401, "")
		}
		var body object
		if json.NewDecoder(r.Body).Decode(&body) != nil || body["complete"] != nil {
			t.Fatal("attempted binding")
		}
		reads++
		target := object{"restore": true, "serial_number": saved.Serial, "device_id": saved.Device, "public_id": saved.Public}
		if reads == 3 {
			delete(target, "serial_number")
		}
		data, _ := json.Marshal(target)
		return response(200, string(data))
	})
	ctx := context.Background()
	target, ok := cloud.Read(ctx, saved.ID, saved.Secret)
	if !ok || !target.Restore || target.Public != saved.Public || target.Device != saved.Device || target.Serial != saved.Serial {
		t.Fatal("invalid recovery target")
	}
	if cloud.Connect(ctx, saved, func() bool {
		t.Fatal("the service attempted to identify a new device during recovery")
		return false
	}) {
		t.Fatal("recovery grant bound an installation")
	}
	if _, ok := cloud.Read(ctx, saved.ID, saved.Secret); ok || reads != 3 {
		t.Fatal("incomplete recovery target")
	}
}
