package main

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/annv1980/rosli-atol-agent/windows/internal/agent"
)

// This substitutes the SCM, HTTPS peer and USB boundary. The deployed
// installer command, grant decoder, durable request and boot check run.
type frozenPC struct {
	t                                                      *testing.T
	a                                                      agent.Access
	dir, journal, mode                                     string
	pid                                                    uint32
	guarded, awake                                         bool
	stops, starts, checks, reads, lookups, grants, prompts int
	last                                                   setupPage
}

func (pc *frozenPC) RoundTrip(req *http.Request) (*http.Response, error) {
	var in map[string]any
	if json.NewDecoder(req.Body).Decode(&in) != nil || req.Method != "POST" {
		pc.t.Fatal("bad request")
	}
	out := map[string]any{"public_id": pc.a.Public}
	status := 200
	switch {
	case strings.HasSuffix(req.URL.Path, "/installations/"+grantID+"/access"):
		if in["secret"] != grantSecret || in["service_version"] != agent.Version {
			pc.t.Fatal("wrong grant")
		}
		if in["complete"] == true {
			pc.grants++
			if in["service_action"] != "restart_idle" || in["serial_number"] != pc.a.Serial || in["service_key_hash"] != fmt.Sprintf("%x", sha256.Sum256([]byte(pc.a.Token))) {
				pc.t.Fatal("unexpected action")
			}
			out["restart_idle_allowed"] = true
			out["service_serial"] = pc.a.Serial
			out["package_sha256"] = strings.Repeat("c", 64)
			out["restart_receipt_id"] = nil
			switch pc.mode {
			case "denied":
				status = 409
			case "late":
				pc.awake = true
			case "changed":
				pc.pid++
			case "unknown", "foreign receipt":
				out["restart_receipt_id"] = legacyUUID
			case "missing receipt status":
				delete(out, "restart_receipt_id")
			case "stale grant":
				out["service_serial"] = "88"
			}
		} else {
			out["restore"] = true
			out["device_id"] = pc.a.Device
			out["serial_number"] = pc.a.Serial
		}
	case strings.HasSuffix(req.URL.Path, "/"+pc.a.Public+"/exchange"):
		if in["token"] != pc.a.Token || in["service_probe"] != true || len(in["results"].([]any)) != 0 || pc.pid != 52 && pc.mode != "alive with request" {
			pc.t.Fatal("leased work or sent results")
		}
		out = map[string]any{"service_serial": pc.a.Serial, "commands": []agent.Command{}}
		if pc.mode == "lost contact" {
			status = 503
		}
	default:
		pc.t.Fatal("unexpected route")
	}
	data, _ := json.Marshal(out)
	return &http.Response{StatusCode: status, Body: io.NopCloser(strings.NewReader(string(data)))}, nil
}

func (pc *frozenPC) pin(pid uint32) (pinnedService, error) {
	if pc.mode == "unverified" {
		return pinnedService{}, foreignService
	}
	return pinnedService{pid: pid, created: int64(pid) * 10, matches: func() bool { return pc.pid == pid }, close: func() {},
		finish: func() (bool, bool) {
			r, e := agent.LoadRestart(pc.dir, pc.a)
			if e != nil || r.PID != pid || pid != 51 || !pc.guarded || pc.awake || pc.prompts != 1 || pc.grants != 1 {
				pc.t.Fatal("unsafe exit")
			}
			if pc.mode == "stop refused" {
				return false, false
			}
			pc.stops++
			if pc.mode == "exit timeout" {
				return true, false
			}
			pc.pid = 0
			if pc.mode == "SCM" {
				pc.pid = 52
			}
			return true, true
		}}, nil
}
func (pc *frozenPC) check(pid uint32) (bool, bool) {
	pc.checks++
	r, e := agent.LoadRestart(pc.dir, pc.a)
	if e != nil || pc.guarded || pid != 52 && pc.mode != "alive with request" || r.ID != grantID {
		pc.t.Fatal("not a fresh owner")
	}
	return agent.SimulatedCloud(pc).CheckRestart(pc.t.Context(), pc.a, agent.Journal{Dir: pc.journal}, r.ID, r.Receipt, func(_ context.Context, s string, c agent.Command) agent.Reply {
		if c.Request != nil || s != pc.a.Serial {
			pc.t.Fatal("submitted document or changed serial")
		}
		switch c.Action {
		case "identify":
			pc.reads++
			if pc.mode == "foreign USB" {
				s = "01"
			}
			if pc.mode == "old proof" {
				c.ID = legacyUUID
			}
			if pc.mode == "changed during read" {
				pc.pid++
			}
			return agent.Reply{ID: c.ID, Data: map[string]any{"deviceInfo": map[string]any{"serial": s}}}
		case "recover":
			if c.ID != legacyUUID {
				pc.t.Fatal("wrong original")
			}
			pc.lookups++
			return agent.Reply{ID: c.ID, Stop: "unresolved_document"}
		default:
			pc.t.Fatal("unexpected device operation", c.Action)
		}
		return agent.Reply{}
	})
}
func (pc *frozenPC) handle() error {
	pc.last = setupPage{}
	current := func() (agent.Access, uint32, error) { return pc.a, pc.pid, nil }
	flow := reconnect{current: current, ask: func(_ uint32, apply bool) bool {
		if apply {
			pc.t.Fatal("reconnected a dead service")
		}
		return false
	}}
	f := stalledServiceRecovery{current: current, pin: pc.pin, dir: pc.dir, journal: pc.journal,
		watch:      func(pid uint32) (func() bool, func(), error) { return func() bool { return !pc.awake }, func() {}, nil },
		waitSilent: func(_ context.Context, silent func() bool) bool { return pc.mode != "alive" && silent() },
		exclude: func() (func(), error) {
			if pc.mode == "DLL" || pc.mode == "late work" && pc.prompts > 0 {
				return nil, notIdle
			}
			pc.guarded = true
			return func() { pc.guarded = false }, nil
		},
		confirm: func(p setupPage) bool {
			if p != restartPrompt(pc.a.Serial) || pc.guarded {
				pc.t.Fatal("wrong prompt")
			}
			pc.prompts++
			return pc.mode != "cancel"
		},
		display: func(p setupPage) {
			if p != restartWait {
				pc.t.Fatal(p)
			}
		},
		authorize:      agent.SimulatedCloud(pc).AllowRestart,
		packageMatches: func(s string) bool { return pc.mode != "different package" && s == strings.Repeat("c", 64) },
		running: func(_ context.Context, old uint32) (uint32, error) {
			if old != 51 {
				pc.t.Fatal("old pid")
			}
			if pc.stops != 1 || pc.guarded {
				pc.t.Fatal("started before release")
			}
			if pc.mode == "start failed" {
				return 0, startUnknown
			}
			if pc.pid == 0 {
				pc.pid = 52
				pc.starts++
			}
			return pc.pid, nil
		},
		check: pc.check}
	setup := installer{cloud: agent.SimulatedCloud(pc), status: func(p setupPage) { pc.last = p },
		manageService: func(ctx context.Context, id, secret string, target agent.SetupTarget) (setupPage, error) {
			return recoverRunning(ctx, id, secret, target.Target, flow, f)
		}}
	return setup.run(pc.t.Context(), grantID, grantSecret)
}

func newFrozenPC(t *testing.T, mode string) *frozenPC {
	a, _ := replacementAccess()
	dir := t.TempDir()
	pc := &frozenPC{t: t, a: a, dir: dir, journal: filepath.Join(dir, "journal"), mode: mode, pid: 51}
	if err := os.Mkdir(pc.journal, 0700); err != nil {
		t.Fatal(err)
	}
	if mode == "unknown" || mode == "no server stop" || mode == "damaged" {
		i := struct{ Binding, ID, Digest, Receipt, Checksum string }{a.Public + "/" + a.Serial + "/" + a.Device, legacyUUID, strings.Repeat("a", 64), strings.Repeat("f", 64), ""}
		raw, _ := json.Marshal(i)
		if mode != "damaged" {
			i.Checksum = fmt.Sprintf("%x", sha256.Sum256(raw))
		}
		raw, _ = json.Marshal(i)
		if err := os.WriteFile(filepath.Join(pc.journal, legacyUUID+".intent"), raw, 0600); err != nil {
			t.Fatal(err)
		}
	}
	return pc
}

func TestInstallerRestoresFrozenService(t *testing.T) {
	for _, mode := range []string{"frozen", "SCM", "unknown", "alive", "unverified", "DLL", "late work", "late", "changed", "denied", "missing receipt status", "stale grant", "cancel", "damaged", "foreign receipt", "no server stop", "different package", "stop refused", "exit timeout", "start failed", "foreign USB", "old proof", "changed during read", "lost contact"} {
		t.Run(mode, func(t *testing.T) {
			pc := newFrozenPC(t, mode)
			err := pc.handle()
			_, pending := agent.LoadRestart(pc.dir, pc.a)
			if pc.guarded || pc.prompts > 1 || pc.stops > 1 || pc.starts > 1 || pc.grants > 1 {
				t.Fatal("duplicate action or leaked lock")
			}
			switch mode {
			case "frozen", "SCM":
				if err != nil || pc.last != restartReady(pc.a.Serial) || pc.stops != 1 || pc.checks != 1 || pc.reads != 1 || !os.IsNotExist(pending) || (pc.starts == 1) != (mode == "frozen") {
					t.Fatal("no recovery", pc, err)
				}
			case "unknown":
				if err != nil || pc.last != restartDisputed || pc.stops != 1 || pc.lookups != 1 || pending != nil {
					t.Fatal("unknown receipt released", pc, err)
				}
			case "exit timeout", "start failed", "foreign USB", "old proof", "changed during read", "lost contact":
				if err != restartUnconfirmed || pc.stops != 1 || pending != nil || pc.last.Title != "" {
					t.Fatal("false success", pc, err)
				}
				if mode == "exit timeout" && pc.starts != 0 {
					t.Fatal("started despite timeout")
				}
			default:
				if pc.stops != 0 || pc.starts != 0 || pc.checks != 0 || pc.last.Title != "" || !os.IsNotExist(pending) || (err == nil) != (mode == "cancel") {
					t.Fatal("unsafe intervention", pc, err)
				}
			}
			t.Logf("exit requests=%d starts=%d identity reads=%d original lookups=%d result=%q error=%v", pc.stops, pc.starts, pc.reads, pc.lookups, pc.last.Title, err)
		})
	}
}

func TestAnotherHelperOnlyRechecksTheReplacement(t *testing.T) {
	pc := newFrozenPC(t, "foreign USB")
	if err := pc.handle(); err != restartUnconfirmed {
		t.Fatal(err)
	}
	pc.mode = "retry"
	if err := pc.handle(); err != nil || pc.stops != 1 || pc.starts != 1 || pc.prompts != 1 || pc.reads != 2 || pc.last != restartReady(pc.a.Serial) {
		t.Fatal("did not resume check", pc, err)
	}
}
