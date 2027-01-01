package agent

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"sync/atomic"
	"testing"
	"testing/synctest"
)

func TestRestartReconcilesOnlyTheOriginalReceipt(t *testing.T) {
	for _, mode := range []string{"verified", "other original", "unknown", "wrong device", "missing journal", "open document"} {
		t.Run(mode, func(t *testing.T) {
			a, cmd, j := sampleAccess(), sale(t), Journal{t.TempDir()}
			ctx := t.Context()
			registrations := 0
			stop := j.execute(ctx, a, cmd, func(_ context.Context, _ string, c Command) Reply { registrations++; return unknown(c.ID) })
			if stop.Stop != "unresolved_document" {
				t.Fatal("missing initial stop")
			}
			receipt, ok := RestartReceipt(j.Dir, a)
			if !ok || receipt != cmd.ID || ReadyForReplacement(j.Dir, a) {
				t.Fatal("confused an unresolved receipt with a safe update")
			}
			path := filepath.Join(j.Dir, cmd.ID) + ".intent"
			before, _ := os.ReadFile(path)
			dev := specimen(cmd.ID, false)
			switch mode {
			case "other original":
				dev.foreignEcho(t, a.ID)
			case "unknown":
				dev.fd = 0
			case "missing journal":
				if err := os.Rename(path, path+".unavailable"); err != nil {
					t.Fatal(err)
				}
			}
			c := NewCloud()
			c.client.Transport = transport(func(req *http.Request) (*http.Response, error) {
				var body object
				if json.NewDecoder(req.Body).Decode(&body) != nil || body["service_probe"] != true || len(body["results"].([]any)) != 0 {
					t.Fatal("reserved work")
				}
				b, _ := json.Marshal(exchange{Serial: a.Serial, Commands: []Command{}})
				return response(200, string(b))
			})
			checks := 0
			probe := func(_ context.Context, s string, job Command) Reply {
				if job.Request != nil || s != a.Serial {
					t.Fatal("registration or foreign register")
				}
				switch job.Action {
				case "identify":
					if mode == "wrong device" {
						s = "555"
					}
					if mode == "open document" {
						return Reply{ID: job.ID, Error: "unavailable"}
					}
					return Reply{ID: job.ID, Data: object{"deviceInfo": object{"serial": s}}}
				case "recover":
					checks++
					if job.ID != cmd.ID || job.check == nil {
						t.Fatal("foreign UUID")
					}
					return inspectReceipt(dev, s, job, *job.check)
				}
				t.Fatal("write command", job.Action)
				return Reply{}
			}
			connected, resolved := c.CheckRestart(ctx, a, j, a.ID, cmd.ID, probe)
			if connected != (mode != "wrong device" && mode != "open document") || resolved != (mode == "verified") || resolved != ReadyForReplacement(j.Dir, a) {
				t.Fatal(mode, connected, resolved)
			}
			if resolved {
				if _, confirmed := c.CheckRestart(ctx, a, j, a.ID, cmd.ID, probe); !confirmed || checks != 1 {
					t.Fatal("lost proof on second check")
				}
			}
			if mode != "missing journal" {
				after, _ := os.ReadFile(path)
				if string(after) != string(before) {
					t.Fatal("intent replaced")
				}
			}
			if registrations != 1 {
				t.Fatal("repeat")
			}
		})
	}
}

type activityModel struct{ held, excluded atomic.Bool }

func (m *activityModel) Begin(ctx context.Context) bool {
	if ctx.Err() != nil || m.excluded.Load() {
		return false
	}
	m.held.Store(true)
	return true
}
func (m *activityModel) Idle() { m.held.Store(false) }

func TestServiceActivityBlocksAnAwakeningWorkerBeforeFirstByte(t *testing.T) {
	a := sampleAccess()
	activity := &activityModel{}
	c := NewCloud()
	sent := 0
	c.client.Transport = serviceTransport{activity: activity, link: make(chan linkRequest), endpoint: api + a.Public + "/exchange", next: transport(func(r *http.Request) (*http.Response, error) {
		activity.excluded.Store(true)
		data, err := io.ReadAll(r.Body)
		sent += len(data)
		if err == nil {
			t.Error("allowed a work poll")
		}
		return nil, io.ErrUnexpectedEOF
	})}
	if _, status := c.poll(t.Context(), a, false, []Reply{}); status != 0 || sent != 0 {
		t.Fatal("stale worker sent work", status, sent)
	}
}

func TestServiceActivityHoldsThroughIntentUSBAndResult(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		ctx, stop := context.WithCancel(t.Context())
		defer stop()
		a, j, cmd := sampleAccess(), Journal{t.TempDir()}, sale(t)
		c := NewCloud()
		m := &activityModel{}
		controls := NewServiceControls()
		controls.Activity = m
		reads, claims, submissions, posts := 0, 0, 0, 0
		var requestID string
		c.client.Transport = transport(func(req *http.Request) (*http.Response, error) {
			var in object
			if err := json.NewDecoder(req.Body).Decode(&in); err != nil {
				return nil, err
			}
			batch := exchange{Serial: a.Serial, Commands: []Command{}}
			if in["service_probe"] != true || in["service_receipt_id"] != nil {
				if !m.held.Load() {
					t.Error("work without lock")
				}
				if id := in["service_receipt_id"]; id != nil {
					if in["service_probe"] != true || id != cmd.ID || requestID == "" || in["service_request_id"] != requestID {
						t.Error("claim not correlated with the original poll")
					}
					claims++
					data, _ := json.Marshal(object{"service_serial": a.Serial, "commands": []Command{}, "service_receipt_id": id, "service_request_id": in["service_request_id"]})
					return response(200, string(data))
				}
				reads++
				if reads == 1 {
					requestID, _ = in["service_request_id"].(string)
					if in["service_copy_check"] != true {
						t.Error("missing copy capability")
					}
					batch.Commands = []Command{cmd}
				} else {
					if len(in["results"].([]any)) != 1 {
						t.Error("no stop")
					}
					posts++
					batch.StopAck = cmd.ID
					stop()
				}
			}
			data, _ := json.Marshal(batch)
			return response(200, string(data))
		})
		c.RunControlled(ctx, a, j, func(_ context.Context, _ string, job Command) Reply {
			if !m.held.Load() || job.Action != "submit" {
				t.Fatal("unlocked USB")
			}
			if _, err := os.Stat(filepath.Join(j.Dir, job.ID+".intent")); err != nil {
				t.Fatal("intent not present")
			}
			submissions++
			return unknown(job.ID)
		}, func() (Access, error) { return a, nil }, controls)
		if claims != 1 || submissions != 1 || posts != 1 || m.held.Load() {
			t.Fatal("incorrect guard lifetime", submissions, posts)
		}
	})
}
