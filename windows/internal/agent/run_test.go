package agent

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"strings"
	"testing"
	"time"
)

// Exercise the actual service loop with the same envelopes as
// AtolServiceInstallationTest. The HTTP transport and USB device stay local.
func TestServiceBindsOneGrantThenFindsTheSameRegisterWithoutABrowser(t *testing.T) {
	a := sampleAccess()
	renewed := a
	renewed.ID = "88888888-2222-4222-9222-555555555555"
	renewed.Secret = strings.Repeat("c", 64)
	const id = "77777777-2222-4222-9222-555555555555"
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	c := NewCloud()
	d := &fakeDevice{}
	requests, reads := 0, 0
	c.client.Transport = transport(func(r *http.Request) (*http.Response, error) {
		requests++
		var body object
		if json.NewDecoder(r.Body).Decode(&body) != nil {
			t.Fatal("bad cloud request")
		}
		if strings.HasSuffix(r.URL.Path, "/exchange") {
			if body["token"] != a.Token || body["service_serial"] != a.Serial || body["secret"] != nil {
				t.Fatal("channel crossed")
			}
		} else if !strings.HasSuffix(r.URL.Path, renewed.ID+"/access") || body["secret"] != renewed.Secret || body["token"] != nil {
			t.Fatal("unrenewed or exposed grant")
		}
		switch requests {
		case 1:
			if body["service_probe"] != true || reads != 0 {
				t.Fatal("touched USB before authorization")
			}
			return response(401, "")
		case 2:
			if body["complete"] != nil || reads != 0 {
				t.Fatal("unverified confirmation")
			}
			return response(200, fmt.Sprintf(`{"public_id":"%s","serial_number":null,"device_id":"rosli"}`, a.Public))
		case 3:
			if body["complete"] != true || body["serial_number"] != a.Serial || reads != 1 {
				t.Fatal("missing device confirmation")
			}
			return response(200, fmt.Sprintf(`{"completed":true,"public_id":"%s","service_serial":"000123"}`, a.Public))
		case 4:
			if body["service_probe"] != false || len(body["results"].([]any)) != 0 {
				t.Fatal("unexpected work")
			}
			return response(200, fmt.Sprintf(`{"commands":[{"id":"%s","device_id":"default","action":"inventory","expires_at":"2099-01-01T10:00:00Z"}],"service_serial":"000123"}`, id))
		case 5:
			results := body["results"].([]any)
			if len(results) != 1 || results[0].(object)["id"] != id {
				t.Fatal("lost discovery")
			}
			data := results[0].(object)["data"].(object)
			if data["deviceId"] != a.Device || data["deviceInfo"].(object)["serial"] != a.Serial || data["deviceInfo"].(object)["secret"] != nil {
				t.Fatal("wrong inventory")
			}
			cancel()
			return response(200, `{"commands":[],"service_serial":"000123"}`)
		}
		t.Fatal("unexpected extra request")
		return nil, nil
	})
	c.Run(ctx, a, Journal{t.TempDir()}, func(_ context.Context, s string, cmd Command) Reply {
		reads++
		if (reads == 1 && cmd.Action != "identify") || (reads == 2 && cmd.Action != "inventory") {
			t.Fatal("unexpected device call")
		}
		return perform(d, s, cmd)
	}, func() (Access, error) { return renewed, nil })
	if requests != 5 || reads != 2 || d.writes != 0 {
		t.Fatal("did not confirm service-only discovery")
	}
}

func TestBoundServiceCanRecoverJournalWithoutUSBOrOriginalSetup(t *testing.T) {
	a := sampleAccess()
	j := Journal{t.TempDir()}
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	sale := sale(t)
	result := j.execute(ctx, a, sale, func(_ context.Context, _ string, cmd Command) Reply {
		return perform(&fakeDevice{}, a.Serial, cmd)
	})
	if result.Error != "" {
		t.Fatal("missing proof")
	}
	c := NewCloud()
	requests := 0
	c.client.Transport = transport(func(r *http.Request) (*http.Response, error) {
		requests++
		if !strings.HasSuffix(r.URL.Path, "/exchange") {
			t.Fatal("reused expired setup")
		}
		switch requests {
		case 1:
			return response(200, `{"commands":[],"service_serial":"000123"}`)
		case 2:
			return response(200, fmt.Sprintf(`{"commands":[{"id":"%s","device_id":"rosli","action":"result"}],"service_serial":"000123"}`, sale.ID))
		case 3:
			var body struct{ Results []Reply }
			if json.NewDecoder(r.Body).Decode(&body) != nil || len(body.Results) != 1 || body.Results[0].Data["uuid"] != sale.ID {
				t.Fatal("journal result not recovered")
			}
			cancel()
			return response(200, `{"commands":[],"service_serial":"000123"}`)
		}
		t.Fatal("unexpected request")
		return nil, nil
	})
	c.Run(ctx, a, Journal{j.Dir}, func(context.Context, string, Command) Reply { t.Fatal("replayed device call"); return Reply{} }, func() (Access, error) { return a, nil })
	if requests != 3 {
		t.Fatal("reconnect incomplete")
	}
}
