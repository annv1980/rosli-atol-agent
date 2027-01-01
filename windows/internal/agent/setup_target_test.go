package agent

import (
	"context"
	"encoding/json"
	"net/http"
	"strings"
	"testing"
)

func TestVersionGrantRequiresPinAndNeverBindsOrStarts(t *testing.T) {
	a := sampleAccess()
	c := NewCloud()
	if ReceiptContract != "claim-copy-v1" {
		t.Fatal("expected copy verification contract")
	}
	target := object{"public_id": a.Public, "serial_number": a.Serial, "device_id": a.Device, "restore": true, "change_version": true, "receipt_contract": ReceiptContract, "work_pending": false, "package_sha256": strings.Repeat("a", 64)}
	c.client.Transport = transport(func(r *http.Request) (*http.Response, error) {
		var request object
		if json.NewDecoder(r.Body).Decode(&request) != nil || strings.HasSuffix(r.URL.Path, "/exchange") {
			t.Fatal("unexpected exchange")
		}
		var out object = target
		if request["complete"] == true {
			out = object{"replace_allowed": true, "public_id": a.Public, "service_serial": a.Serial}
		}
		raw, _ := json.Marshal(out)
		return response(200, string(raw))
	})
	ctx := context.Background()
	if _, ok := c.Read(ctx, a.ID, a.Secret); ok {
		t.Fatal("service could read an installer-only grant")
	}
	if t1, ok := c.ReadSetup(ctx, a.ID, a.Secret); !ok || !t1.ChangeVersion || !t1.Restore {
		t.Fatal("missing replacement grant")
	}
	for _, key := range []string{"change_version", "receipt_contract", "work_pending", "package_sha256", "restore", "serial_number", "device_id", "public_id"} {
		saved := target[key]
		delete(target, key)
		if _, ok := c.ReadSetup(ctx, a.ID, a.Secret); ok {
			t.Error(key)
		}
		target[key] = saved
	}
	if c.AllowStart(ctx, a.ID, a.Secret, a) || c.AllowReconnect(ctx, a.ID, a.Secret, a) || !c.AllowReplacement(ctx, a.ID, a.Secret, a) {
		t.Fatal("mixed authorizations")
	}
}
