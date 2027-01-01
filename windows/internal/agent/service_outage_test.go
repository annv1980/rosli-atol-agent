package agent

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"testing"
	"testing/synctest"
	"time"
)

// Exercise the real HTTP entry point on both sides of the old preview's
// cutoff. Neither its clock nor the setup grant controls a bound service.
func TestBoundServiceHasNoCalendarCutoff(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		a, client := sampleAccess(), NewCloud()
		polls := 0
		client.client.Transport = transport(func(r *http.Request) (*http.Response, error) {
			if r.URL.String() != expectedAPI+a.Public+"/exchange" {
				t.Fatal("unexpected enrollment")
			}
			polls++
			data, _ := json.Marshal(exchange{Serial: a.Serial, Commands: []Command{}})
			return response(http.StatusOK, string(data))
		})
		cutoff := time.Date(2026, 12, 29, 21, 43, 3, 0, time.UTC)
		for i, at := range []time.Time{cutoff.Add(-time.Second), cutoff, cutoff.Add(time.Second), cutoff.AddDate(20, 0, 0)} {
			time.Sleep(time.Until(at))
			if _, code := client.poll(t.Context(), a, false, []Reply{}); code != http.StatusOK || polls != i+1 {
				t.Fatalf("bound service stopped polling at %v, status %d, requests %d", at, code, polls)
			}
		}
	})
}

// Keep the Windows service loop, but replace HTTP and USB. Simulate an outage
// longer than the personal download's lifetime without creating any cash jobs.
func TestBoundServicePollsAgainAfterEndpointReturns(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		time.Sleep(time.Until(time.Date(2026, 12, 29, 21, 43, 0, 0, time.UTC)))
		ctx, cancel := context.WithTimeout(t.Context(), 70*time.Minute)
		defer cancel()
		access, client := sampleAccess(), NewCloud()
		start := time.Now()
		offline, online, resumed := 0, 0, 0
		client.client.Transport = transport(func(r *http.Request) (*http.Response, error) {
			var body object
			if r.URL.String() != expectedAPI+access.Public+"/exchange" || json.NewDecoder(r.Body).Decode(&body) != nil ||
				body["token"] != access.Token || body["service_serial"] != access.Serial {
				t.Error("changed endpoint, identity or enrollment after a network error")
				cancel()
				return nil, errors.New("unexpected request")
			}
			switch elapsed := time.Since(start); {
			case elapsed < 4*time.Second:
				online++
			case elapsed < 65*time.Minute:
				offline++
				return nil, errors.New("test endpoint is offline")
			default:
				resumed++
				if resumed == 2 {
					cancel()
				}
			}
			data, _ := json.Marshal(exchange{Serial: access.Serial, Commands: []Command{}})
			return response(http.StatusOK, string(data))
		})
		client.RunControlled(ctx, access, Journal{Dir: t.TempDir()}, func(context.Context, string, Command) Reply {
			t.Fatal("no USB operation is required to resume polling")
			return Reply{}
		}, func() (Access, error) { return access, nil }, NewServiceControls())
		if online < 2 || offline < 2 || resumed != 2 || ctx.Err() != context.Canceled {
			t.Fatalf("polls before=%d offline=%d after=%d, stop=%v", online, offline, resumed, ctx.Err())
		}
	})
}
