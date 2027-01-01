package agent

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"time"
)

// IdleRequest runs on the exchange worker. A request to leave the loop
// is accepted only before an empty work poll, never during a link probe.
type IdleRequest func(reconnect func())

const IdleResponseWindow = 5 * time.Second

// QueueIdle never waits for a busy worker or replaces a pending request.
// Check the deadline on the worker, before looking up an event by name.
func QueueIdle(requests chan<- IdleRequest, request IdleRequest) {
	deadline := time.Now().Add(IdleResponseWindow)
	select {
	case requests <- func(renew func()) {
		if time.Now().Before(deadline) {
			request(renew)
		}
	}:
	default:
	}
}

// WorkActivity is a process-wide exclusion shared with USB children.
// Only the service executable supplies one. A blocked worker cannot let
// an old work request through after the installer takes the exclusive lock.
type WorkActivity interface {
	Begin(context.Context) bool
	Idle()
}

type serviceTransport struct {
	activity WorkActivity
	next     http.RoundTripper
	requests <-chan IdleRequest
	link     <-chan linkRequest
	endpoint string
}

func (c Cloud) RunControlled(ctx context.Context, a Access, j Journal, invoke DeviceCall, reload func() (Access, error), controls ServiceControls) {
	client := *c.client
	next := client.Transport
	if next == nil {
		next = http.DefaultTransport
		if defaults, ok := next.(*http.Transport); ok {
			next = defaults.Clone()
		}
	}
	if controls.Activity != nil {
		if !controls.Activity.Begin(ctx) {
			return
		}
		defer controls.Activity.Idle()
		call := invoke
		invoke = func(ctx context.Context, serial string, cmd Command) Reply {
			if !controls.Activity.Begin(ctx) {
				return unknown(cmd.ID)
			}
			return call(ctx, serial, cmd)
		}
	}
	client.Transport = serviceTransport{activity: controls.Activity, next: next, requests: controls.Idle, link: controls.link, endpoint: endpoint(Environment()) + a.Public + "/exchange"}
	Cloud{client: &client}.Run(ctx, a, j, invoke, reload)
}

func (s serviceTransport) renew() {
	if idle, ok := s.next.(interface{ CloseIdleConnections() }); ok {
		idle.CloseIdleConnections()
	}
}

func (s serviceTransport) RoundTrip(req *http.Request) (*http.Response, error) {
	if req.Method == http.MethodPost && req.URL.String() == s.endpoint && req.GetBody != nil && req.Context().Err() == nil {
		stage := pollKind(req)
		if stage == idlePoll {
			select {
			case action := <-s.requests:
				if action != nil {
					releaseStandby(req.Context())
					if s.activity != nil {
						s.activity.Idle()
					}
					action(s.renew)
				}
			case control := <-s.link:
				control.run(req.Context(), func() {
					releaseStandby(req.Context())
					s.renew()
				})
			default:
			}
		}
		if stage != uncontrolled && s.link != nil && req.Context().Err() == nil {
			if s.activity != nil {
				s.activity.Idle()
			}
			return s.dispatch(req, stage)
		}
	}
	if err := req.Context().Err(); err != nil {
		req.Body.Close()
		return nil, err
	}
	if s.activity != nil && !s.activity.Begin(req.Context()) {
		req.Body.Close()
		return nil, errResponse
	}
	return s.next.RoundTrip(req)
}

type pollStage uint8

const (
	uncontrolled pollStage = iota
	bindingProbe
	idlePoll
)

// Ignore the contents of result rows. A receipt claim, submitted reply
// or unknown envelope must never be treated as an idle worker.
func pollKind(req *http.Request) pollStage {
	body, err := req.GetBody()
	if err != nil {
		return uncontrolled
	}
	defer body.Close()
	var poll struct {
		Probe   *bool           `json:"service_probe"`
		Results []struct{}      `json:"results"`
		Serial  string          `json:"service_serial"`
		Token   string          `json:"token"`
		Request json.RawMessage `json:"service_request_id"`
		Copy    json.RawMessage `json:"service_copy_check"`
		Session json.RawMessage `json:"service_single_session"`
		Wait    json.RawMessage `json:"service_wait"`
	}
	d := json.NewDecoder(body)
	d.DisallowUnknownFields()
	if d.Decode(&poll) != nil || d.Decode(new(any)) != io.EOF || poll.Probe == nil || poll.Results == nil || len(poll.Results) != 0 || poll.Serial == "" || poll.Token == "" {
		return uncontrolled
	}
	// Capability flags never carry a result or a claim.
	for _, flag := range []json.RawMessage{poll.Copy, poll.Session, poll.Wait} {
		if flag != nil && (*poll.Probe || string(flag) != "true") {
			return uncontrolled
		}
	}
	if !*poll.Probe {
		if poll.Wait != nil && (poll.Session == nil || poll.Request == nil) {
			return uncontrolled
		}
		return idlePoll
	}
	if poll.Request != nil {
		return uncontrolled
	}
	return bindingProbe
}
