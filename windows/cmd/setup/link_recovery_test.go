package main

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"strings"
	"sync/atomic"
	"testing"
	"testing/synctest"
	"time"

	"github.com/annv1980/rosli-atol-agent/windows/internal/agent"
)

type stalledService struct {
	t                                                 *testing.T
	access                                            agent.Access
	begun                                             chan struct{}
	probes, authorizations, renewals, reads, received int
	requested                                         atomic.Bool
	late, dial                                        bool
	dials                                             int
}

func (f *stalledService) CloseIdleConnections() { f.renewals++ }
func (f *stalledService) RoundTrip(req *http.Request) (*http.Response, error) {
	if req.URL.Scheme != "https" || req.URL.Host != "stage.example.invalid" || req.Header.Get("Cookie") != "" || req.Header.Get("Authorization") != "" {
		f.t.Fatal("incorrect stage destination or browser credentials")
	}
	if f.dial && strings.HasSuffix(req.URL.Path, "/exchange") && f.probes == 1 && f.dials == 0 {
		// Pause before net/http can read the first byte of a work poll.
		f.dials++
		close(f.begun)
		<-req.Context().Done()
		replay, err := req.GetBody()
		if err != nil {
			return nil, err
		}
		defer replay.Close()
		for _, reader := range []io.Reader{req.Body, replay} {
			if data, err := io.ReadAll(reader); err == nil || len(data) != 0 {
				f.t.Error("cancelled work poll could still reserve work")
			}
		}
		return nil, req.Context().Err()
	}
	var body map[string]any
	if err := json.NewDecoder(req.Body).Decode(&body); err != nil {
		return nil, err
	}
	reply := func(out map[string]any) (*http.Response, error) {
		data, _ := json.Marshal(out)
		return &http.Response{StatusCode: 200, Body: io.NopCloser(strings.NewReader(string(data)))}, nil
	}
	a := f.access
	if strings.HasSuffix(req.URL.Path, "/access") {
		if body["secret"] != grantSecret || !strings.HasSuffix(req.URL.Path, "/"+grantID+"/access") {
			f.t.Error("different grant")
		}
		if body["complete"] == true {
			if body["service_action"] != "reconnect" || body["serial_number"] != a.Serial {
				f.t.Error("unrelated permission")
			}
			f.authorizations++
			return reply(map[string]any{"public_id": a.Public, "service_serial": a.Serial, "reconnect_allowed": true})
		}
		return reply(map[string]any{"public_id": a.Public, "serial_number": a.Serial, "device_id": a.Device, "restore": true})
	}
	if body["token"] != a.Token || body["service_serial"] != a.Serial || !strings.HasSuffix(req.URL.Path, "/"+a.Public+"/exchange") {
		f.t.Error("wrong service")
	}
	commands := []agent.Command{}
	if body["service_probe"] == true {
		f.probes++
		if f.probes == 1 && !f.dial {
			close(f.begun)
			<-req.Context().Done()
			if !f.late {
				return nil, req.Context().Err()
			}
		}
	} else {
		rows := body["results"].([]any)
		if len(rows) > 0 {
			raw, _ := json.Marshal(rows)
			var got []agent.Reply
			if json.Unmarshal(raw, &got) != nil || len(got) != 1 || got[0].ID != legacyUUID || got[0].Data["serial"] != a.Serial {
				f.t.Error("foreign answer")
			} else {
				f.received++
			}
		} else if f.requested.Load() && f.reads == 0 {
			expires := time.Now().Add(time.Minute)
			commands = append(commands, agent.Command{ID: legacyUUID, Device: a.Device, Action: "state", Serial: a.Serial, Expires: &expires})
		}
	}
	return reply(map[string]any{"service_serial": a.Serial, "commands": commands})
}

func TestRestoreRunningServiceFromInstallerThroughFreshRead(t *testing.T) {
	for _, mode := range []string{"probe", "late", "dial"} {
		synctest.Test(t, func(t *testing.T) {
			ctx, stop := context.WithCancel(t.Context())
			defer stop()
			a, _ := replacementAccess()
			f := &stalledService{t: t, access: a, begun: make(chan struct{}), late: mode == "late", dial: mode == "dial"}
			controls := agent.NewServiceControls()
			dir := t.TempDir()
			done := make(chan struct{})
			go func() {
				defer close(done)
				agent.SimulatedCloud(f).RunControlled(ctx, a, agent.Journal{Dir: dir}, func(_ context.Context, serial string, c agent.Command) agent.Reply {
					if c.Action != "state" || c.ID != legacyUUID || serial != a.Serial || c.Serial != serial || !f.requested.Load() {
						t.Error("unexpected USB access")
					}
					f.reads++
					return agent.Reply{ID: c.ID, Data: map[string]any{"serial": serial}}
				}, func() (agent.Access, error) { return a, nil }, controls)
			}()
			<-f.begun
			synctest.Wait()
			accepted := 0
			s := installer{cloud: agent.SimulatedCloud(f), status: func(page setupPage) {
				if page != reconnectAccepted || f.reads != 0 || f.received != 0 {
					t.Fatal("premature success")
				}
				accepted++
			}}
			s.manageService = func(ctx context.Context, id, secret string, target agent.SetupTarget) (setupPage, error) {
				r := reconnect{
					current: func() (agent.Access, uint32, error) { return a, 41, nil },
					ask: func(pid uint32, apply bool) bool {
						ack := make(chan struct{})
						controls.QueueLink(func(renew func()) {
							if apply {
								renew()
							}
							close(ack)
						})
						select {
						case <-ack:
							return pid == 41
						case <-time.After(agent.IdleResponseWindow):
							return false
						}
					},
					confirm:   func(serial string) bool { return serial == a.Serial && f.renewals == 0 },
					authorize: agent.SimulatedCloud(f).AllowReconnect,
				}
				return reconnectAccepted, r.run(ctx, id, secret, target.Target)
			}
			if err := s.run(ctx, grantID, grantSecret); err != nil {
				t.Fatal(err)
			}
			synctest.Wait()
			if accepted != 1 || f.authorizations != 1 || f.renewals != 1 || f.reads != 0 {
				t.Fatal("unexpected action", accepted, f.authorizations, f.renewals)
			}
			f.requested.Store(true) // the separate, ordinary device check
			time.Sleep(4 * time.Second)
			synctest.Wait()
			stop()
			<-done
			if f.probes+f.dials != 2 || f.reads != 1 || f.received != 1 || !agent.ReadyForReplacement(dir, a) {
				t.Fatal("fresh answer missing", f.probes, f.reads, f.received)
			}
		})
	}
}
