package agent

import (
	"context"
	"encoding/json"
	"net/http"
	"testing"
	"time"
)

type idleTransport struct {
	transport
	closed int
}

func (t *idleTransport) CloseIdleConnections() { t.closed++ }

func TestOnlyAnEmptyServicePollCanReconnect(t *testing.T) {
	a := sampleAccess()
	c := NewCloud()
	controls := make(chan IdleRequest, 1)
	calls := 0
	tport := &idleTransport{transport: func(r *http.Request) (*http.Response, error) {
		calls++
		data, _ := json.Marshal(exchange{Serial: a.Serial, Commands: []Command{}})
		return response(200, string(data))
	}}
	c.client.Transport = serviceTransport{next: tport, requests: controls, endpoint: api + a.Public + "/exchange"}
	controls <- func(f func()) { f() }
	ctx := context.Background()
	if !c.Bound(ctx, a) {
		t.Fatal("probe")
	}
	_, _ = c.poll(ctx, a, false, []Reply{{ID: sale(t).ID}})
	if len(controls) != 1 || tport.closed != 0 {
		t.Fatal("probe or result accepted a control")
	}
	_, _ = c.poll(ctx, a, false, []Reply{})
	_, _ = c.poll(ctx, a, false, []Reply{})
	if calls != 4 || tport.closed != 1 || len(controls) != 0 {
		t.Fatal("did not reconnect once before empty poll")
	}
}
func TestControlCannotInterruptTheOnlyWorker(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	c := NewCloud()
	a := sampleAccess()
	j := Journal{Dir: t.TempDir()}
	cmd := sale(t)
	calls := 0
	controls := make(chan IdleRequest, 1)
	entered, release, done := make(chan struct{}), make(chan struct{}), make(chan struct{})
	c.client.Transport = transport(func(r *http.Request) (*http.Response, error) {
		var body object
		if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
			return nil, err
		}
		if id := body["service_receipt_id"]; id != nil {
			raw, _ := json.Marshal(object{"service_serial": a.Serial, "commands": []Command{}, "service_receipt_id": id, "service_request_id": body["service_request_id"]})
			return response(200, string(raw))
		}
		calls++
		cmds := []Command{}
		if calls == 2 {
			cmds = append(cmds, cmd)
		}
		data, _ := json.Marshal(exchange{Serial: a.Serial, Commands: cmds})
		return response(200, string(data))
	})
	go func() {
		defer close(done)
		c.RunControlled(ctx, a, j, func(_ context.Context, _ string, c Command) Reply {
			close(entered)
			<-release
			return unknown(c.ID)
		}, func() (Access, error) { return a, nil }, ServiceControls{Idle: controls})
	}()
	select {
	case <-entered:
	case <-time.After(5 * time.Second):
		close(release)
		t.Fatal("no worker")
	}
	controls <- func(f func()) { t.Error("busy worker claimed idle") }
	select {
	case <-done:
		t.Error("stopped the worker")
	default:
	}
	cancel()
	close(release)
	select {
	case <-done:
	case <-time.After(5 * time.Second):
		t.Fatal("test worker")
	}
	if calls != 2 || len(controls) != 1 {
		t.Fatal("concurrent executor or false acknowledgement")
	}
}

func TestReconnectNeedsItsOwnPermissionAndSameRegister(t *testing.T) {
	a := sampleAccess()
	c := NewCloud()
	for _, mode := range []string{"valid", "start", "both", "other", "lost"} {
		c.client.Transport = transport(func(r *http.Request) (*http.Response, error) {
			var body object
			if json.NewDecoder(r.Body).Decode(&body) != nil || body["service_action"] != "reconnect" || body["complete"] != true {
				t.Fatal("wrong request")
			}
			v := object{"public_id": a.Public, "service_serial": a.Serial, "reconnect_allowed": true}
			switch mode {
			case "start":
				delete(v, "reconnect_allowed")
				v["start_allowed"] = true
			case "both":
				v["start_allowed"] = true
			case "other":
				v["service_serial"] = "999"
			case "lost":
				return response(503, "")
			}
			raw, _ := json.Marshal(v)
			return response(200, string(raw))
		})
		if c.AllowReconnect(context.Background(), a.ID, a.Secret, a) != (mode == "valid") {
			t.Error(mode)
		}
	}
}

func TestCooperativeExitDoesNotRequestAnotherJob(t *testing.T) {
	ctx, finish := context.WithCancel(context.Background())
	defer finish()
	a := sampleAccess()
	c := NewCloud()
	contacts := 0
	c.client.Transport = transport(func(r *http.Request) (*http.Response, error) {
		contacts++
		if contacts > 1 {
			finish()
			t.Error("polled after consent")
		}
		raw, _ := json.Marshal(exchange{Serial: a.Serial, Commands: []Command{}})
		return response(200, string(raw))
	})
	controls := make(chan IdleRequest, 1)
	controls <- func(func()) { finish() }
	c.RunControlled(ctx, a, Journal{Dir: t.TempDir()}, func(context.Context, string, Command) Reply { t.Fatal("touched device"); return Reply{} }, func() (Access, error) { return a, nil }, ServiceControls{Idle: controls})
	if contacts != 1 || ctx.Err() == nil {
		t.Fatal("no controlled exit")
	}
}
