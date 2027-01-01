package agent

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"reflect"
	"testing"
)

// Use the actual HTTP client and redirect policy. The fake transport must
// never receive a grant at /exchange or a service key at /access.
func TestSetupAndServiceUseOnlyTheCompiledDestination(t *testing.T) {
	ctx, a, cloud := t.Context(), sampleAccess(), NewCloud()
	access := expectedAPI + "installations/" + a.ID + "/access"
	exchange := expectedAPI + a.Public + "/exchange"
	requests := 0
	reported := false
	cloud.client.Transport = transport(func(r *http.Request) (*http.Response, error) {
		requests++
		var body object
		if r.Method != http.MethodPost || json.NewDecoder(r.Body).Decode(&body) != nil {
			t.Fatal("unexpected method or payload")
		}
		switch r.URL.String() {
		case access:
			if body["secret"] != a.Secret || body["service_version"] != Version || body["token"] != nil {
				t.Fatal("wrong installation envelope")
			}
			if body["failure"] == "device_busy" {
				reported = true
				return response(200, `{"completed":false}`)
			}
			if body["service_action"] == "replace" {
				return response(200, fmt.Sprintf(`{"replace_allowed":true,"public_id":%q,"service_serial":%q}`, a.Public, a.Serial))
			}
			if body["complete"] == true {
				return response(200, fmt.Sprintf(`{"completed":true,"public_id":%q,"service_serial":%q}`, a.Public, a.Serial))
			}
			return response(200, fmt.Sprintf(`{"public_id":%q,"device_id":%q,"serial_number":%q}`, a.Public, a.Device, a.Serial))
		case exchange:
			if body["token"] != a.Token || body["service_serial"] != a.Serial || body["secret"] != nil || body["service_version"] != nil {
				t.Fatal("wrong service envelope")
			}
			if body["service_receipt_id"] == a.ID {
				return response(200, fmt.Sprintf(`{"service_serial":%q,"commands":[],"service_receipt_id":%q,"service_request_id":"claim"}`, a.Serial, a.ID))
			}
			return response(200, fmt.Sprintf(`{"commands":[],"service_serial":%q}`, a.Serial))
		default:
			t.Fatal("unexpected destination")
			return nil, errResponse
		}
	})
	if _, ok := cloud.ReadSetup(ctx, a.ID, a.Secret); !ok || !cloud.bind(ctx, a) || !cloud.Bound(ctx, a) {
		t.Fatal("setup, bind or probe failed")
	}
	cloud.Report(ctx, a.ID, a.Secret, "device_busy")
	if ready, _, _ := cloud.CheckPOS(ctx, a, false); !ready || !cloud.AllowReplacement(ctx, a.ID, a.Secret, a) {
		t.Fatal("setup checks failed")
	}
	if _, status := cloud.poll(ctx, a, false, []Reply{}); status != 200 || cloud.claimReceipt(ctx, a, a.ID, "claim") != 200 || requests != 8 || !reported {
		t.Fatal("unexpected service exchanges")
	}
}

func TestRedirectCannotAuthorizeSetupOrAcknowledgeAQueuedResult(t *testing.T) {
	ctx, a := t.Context(), sampleAccess()
	for _, code := range []int{301, 302, 303, 307, 308} {
		for _, dest := range []string{"https://old.example.invalid/", "https://unrelated.invalid/", "/other"} {
			t.Run(fmt.Sprintf("%d/%s", code, dest), func(t *testing.T) {
				c := NewCloud()
				calls := 0
				expected := expectedAPI + "installations/" + a.ID + "/access"
				c.client.Transport = transport(func(r *http.Request) (*http.Response, error) {
					calls++
					if r.Method != http.MethodPost || r.URL.String() != expected || calls > 4 {
						t.Fatal("redirect or alternate origin followed")
					}
					res, _ := response(code, "")
					res.Header.Set("Location", dest)
					return res, nil
				})
				if _, ok := c.ReadSetup(ctx, a.ID, a.Secret); ok || c.AllowReplacement(ctx, a.ID, a.Secret, a) || calls != 2 {
					t.Fatal("unexpected permission")
				}
				expected = expectedAPI + a.Public + "/exchange"
				if c.Bound(ctx, a) || calls != 3 {
					t.Fatal("redirect acknowledged a binding probe")
				}
				pending := []Reply{{ID: a.ID, Error: "unavailable"}}
				journal := Journal{t.TempDir()}
				noUSB := func(context.Context, string, Command) Reply {
					t.Fatal("unexpected USB access")
					return Reply{}
				}
				got, status := c.step(ctx, a, journal, pending, noUSB)
				if status != code || !reflect.DeepEqual(got, pending) || calls != 4 {
					t.Fatal("lost queued result or retried the request")
				}
				c.client.Transport = transport(func(r *http.Request) (*http.Response, error) {
					calls++
					var body struct{ Results []Reply }
					if r.URL.String() != expected || json.NewDecoder(r.Body).Decode(&body) != nil || !reflect.DeepEqual(body.Results, pending) {
						t.Fatal("changed endpoint or queued result on recovery")
					}
					data, _ := json.Marshal(exchange{Serial: a.Serial, Commands: []Command{}})
					return response(200, string(data))
				})
				if remaining, status := c.step(ctx, a, journal, got, noUSB); status != 200 || len(remaining) != 0 || calls != 5 {
					t.Fatal("result not acknowledged after recovery")
				}
			})
		}
	}
}

func TestInputCannotSelectAnotherAPI(t *testing.T) {
	ctx, a, c := t.Context(), sampleAccess(), NewCloud()
	calls := 0
	c.client.Transport = transport(func(r *http.Request) (*http.Response, error) {
		calls++
		if calls != 1 || r.URL.String() != expectedAPI+"installations/"+a.ID+"/access" {
			t.Fatal("input changed the service destination")
		}
		data, _ := json.Marshal(object{"public_id": a.Public, "device_id": a.Device, "endpoint": "https://unrelated.invalid/"})
		return response(200, string(data))
	})
	if _, ok := c.ReadSetup(ctx, a.ID, a.Secret); ok || calls != 1 {
		t.Fatal("accepted a destination from the server")
	}
	for _, bad := range []string{"https://unrelated.invalid/", "../../other", a.ID + "?host=unrelated.invalid", "//unrelated.invalid"} {
		invalid := a
		invalid.ID, invalid.Public = bad, bad
		if _, ok := c.ReadSetup(ctx, bad, a.Secret); ok || c.bind(ctx, invalid) || c.Bound(ctx, invalid) || c.claimReceipt(ctx, invalid, a.ID, "claim") != 0 {
			t.Fatal("accepted invalid route identifier")
		}
	}
}
