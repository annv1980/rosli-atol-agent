package agent

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"strings"
	"testing"
)

type transport func(*http.Request) (*http.Response, error)

func (f transport) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }
func response(code int, data string) (*http.Response, error) {
	return &http.Response{StatusCode: code, Body: io.NopCloser(strings.NewReader(data)), Header: make(http.Header)}, nil
}

func TestLostBindingResponseProbesOwnKeyBeforeReopeningUSB(t *testing.T) {
	a := sampleAccess()
	cloud := NewCloud()
	var attempts, probes int
	cloud.client.Transport = transport(func(r *http.Request) (*http.Response, error) {
		if r.Method != "POST" || !strings.HasPrefix(r.URL.String(), api) || r.URL.RawQuery != "" {
			t.Fatal("unexpected request")
		}
		var body object
		if json.NewDecoder(r.Body).Decode(&body) != nil {
			t.Fatal("invalid request")
		}
		if strings.HasSuffix(r.URL.Path, "/exchange") {
			if body["service_probe"] != true || body["service_serial"] != a.Serial || body["token"] != a.Token {
				t.Fatal("unsafe probe")
			}
			if attempts == 0 {
				return response(401, "")
			}
			return response(200, `{"commands":[],"service_serial":"000123"}`)
		}
		if body["service_version"] != Version || body["secret"] != a.Secret || body["token"] != nil {
			t.Fatal("unexpected handoff")
		}
		if body["complete"] == true {
			if body["service_key_hash"] == nil || body["service_key_hash"] == a.Token {
				t.Fatal("key was not hashed")
			}
			attempts++
			return nil, io.ErrUnexpectedEOF
		}
		return response(200, fmt.Sprintf(`{"public_id":"%s","serial_number":"000123","device_id":"rosli"}`, a.Public))
	})
	probe := func() bool { probes++; return true }
	if cloud.Connect(t.Context(), a, probe) || !cloud.Connect(t.Context(), a, probe) || probes != 1 || attempts != 1 {
		t.Fatal("unsafe reactivation")
	}
}

func TestCloudNeverRunsUnacknowledgedOrForeignBatch(t *testing.T) {
	a := sampleAccess()
	var calls int
	invoke := func(context.Context, string, Command) Reply { calls++; return Reply{} }
	pending := []Reply{{ID: a.ID, Error: "unavailable"}}
	for _, body := range []string{`{}`, `{"commands":[],"service_serial":"000111"}`, `{"commands":[{},{}],"service_serial":"000123"}`, `{"commands":[],"service_serial":"000123"} []`} {
		c := NewCloud()
		c.client.Transport = transport(func(r *http.Request) (*http.Response, error) { return response(200, body) })
		retained, status := c.step(t.Context(), a, Journal{t.TempDir()}, pending, invoke)
		if len(retained) != 1 || status == 200 || calls != 0 {
			t.Fatal("accepted malformed reply")
		}
	}
}
func TestRenewalNeverReplacesTheServiceKeyOrBinding(t *testing.T) {
	first := sampleAccess()
	next := first
	next.ID = "99999999-2222-4222-9222-555555555555"
	next.Secret = strings.Repeat("c", 64)
	next.Token = strings.Repeat("e", 64)
	updated, ok := first.Renew(next)
	if !ok || updated.Token != first.Token || updated.ID != next.ID || updated.Secret != next.Secret {
		t.Fatal("renewal lost the original key or reused the old grant")
	}
	for _, change := range []func(*Access){
		func(a *Access) { a.Public = first.ID },
		func(a *Access) { a.Device = "second" },
		func(a *Access) { a.Serial = "123" },
		func(a *Access) { a.Secret = "" },
	} {
		bad := next
		change(&bad)
		if got, ok := first.Renew(bad); ok || got != first {
			t.Fatal("replaced a different binding")
		}
	}
}
