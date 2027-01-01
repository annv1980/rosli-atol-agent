package main

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/annv1980/rosli-atol-agent/windows/internal/agent"
)

const grantID = "11111111-2222-4333-8444-555555555555"
const serialNumber = "000123"

var grantSecret = strings.Repeat("a", 64)

type setupFixture struct {
	*testing.T
	target   agent.Target
	trace    []string
	reads    int
	scenario string
	cancel   context.CancelFunc
}

func (f *setupFixture) ReadSetup(_ context.Context, id, secret string) (agent.SetupTarget, bool) {
	if id != grantID || secret != grantSecret {
		f.Fatal("wrong grant")
	}
	f.trace = append(f.trace, "read")
	f.reads++
	target := f.target
	if f.reads == 2 && f.scenario == "changed" {
		target.Device = "other"
	}
	result := agent.SetupTarget{Target: target}
	if f.scenario == "fresh-pos" || f.scenario == "existing-pos" || f.scenario == "failed-pos" {
		result.Automatic = true
		result.Installed = f.scenario != "fresh-pos"
	}
	if f.scenario == "version" || f.scenario == "pending" {
		pending := f.scenario == "pending"
		result.ChangeVersion = true
		result.WorkPending = &pending
		result.PackageDigest = strings.Repeat("c", 64)
	}
	return result, f.scenario != "disabled" && !(f.reads == 2 && f.scenario == "expired")
}
func (f *setupFixture) IdentifySetup(context.Context, string, string, string, agent.Access, agent.Access) (agent.SetupTarget, bool) {
	f.Fatal("unexpected serial detection on a directed download")
	return agent.SetupTarget{}, false
}

func (f *setupFixture) Report(_ context.Context, id, secret, reason string) {
	if id != grantID || secret != grantSecret {
		f.Fatal("wrong failure target")
	}
	f.trace = append(f.trace, "report:"+reason)
}
func (f *setupFixture) CheckPOS(_ context.Context, a agent.Access, resume bool) (bool, bool, time.Duration) {
	if resume != (f.scenario != "fresh-pos") {
		f.Fatal("unexpected resume")
	}
	f.trace = append(f.trace, "pos")
	if a.ID != grantID || a.Secret != grantSecret {
		f.Fatal("the current grant is required")
	}
	return f.scenario != "failed-pos", f.scenario == "failed-pos", 0
}
func (f *setupFixture) Bound(_ context.Context, a agent.Access) bool {
	f.trace = append(f.trace, "probe")
	if a.Token != strings.Repeat("d", 64) {
		f.Fatal("probed a new key instead of the one retained by the service")
	}
	if f.scenario == "timeout" {
		f.cancel()
		return false
	}
	return true
}
func (f *setupFixture) flow() installer {
	return installer{
		cloud: f,
		prepareDriver: func(first bool) error {
			f.trace = append(f.trace, "driver")
			if first != (f.target.Serial == "") {
				f.Fatal("wrong license flow")
			}
			switch f.scenario {
			case "decline":
				return cancelled
			case "driver":
				return errors.New("driver unavailable")
			}
			return nil
		},
		identify: func(expected string) (string, string) {
			f.trace = append(f.trace, "usb")
			if expected != f.target.Serial {
				f.Fatal("unexpected target")
			}
			switch f.scenario {
			case "busy":
				return "", "usb_open_3"
			case "unclosed":
				return "", "receipt_state"
			case "foreign":
				return "123", ""
			}
			return serialNumber, ""
		},
		confirmTransition: func(serial string) bool {
			f.trace = append(f.trace, "confirm")
			if serial != serialNumber || serial != f.target.Serial {
				f.Fatal("unexpected consent")
			}
			return f.scenario != "cancel"
		},
		install: func(a agent.Access) (agent.Access, error) {
			f.trace = append(f.trace, "install")
			if !a.Valid() || a.Public != f.target.Public || a.Device != f.target.Device || a.Serial != serialNumber || a.Token == grantSecret {
				f.Fatal("invalid binding")
			}
			switch f.scenario {
			case "conflict":
				return a, conflict
			case "start":
				return a, errors.New("start uncertain")
			case "mismatch":
				a.Serial = "123"
			}
			a.Token = strings.Repeat("d", 64)
			return a, nil
		},
	}
}

func TestInstallerOrder(t *testing.T) {
	for _, test := range []struct {
		scenario, want string
		failure        bool
	}{
		{"new", "read driver usb read install probe", false},
		{"existing", "read driver usb confirm read install probe", false},
		{"disabled", "read", true},
		{"decline", "read driver", false},
		{"driver", "read driver report:installation_failed", true},
		{"foreign", "read driver usb report:wrong_device", true},
		{"busy", "read driver usb report:device_busy", true},
		{"unclosed", "read driver usb report:device_unavailable", true},
		{"cancel", "read driver usb confirm", false},
		{"expired", "read driver usb confirm read", true},
		{"changed", "read driver usb confirm read", true},
		{"conflict", "read driver usb confirm read install report:wrong_connection", true},
		{"start", "read driver usb confirm read install", true},
		{"mismatch", "read driver usb confirm read install", true},
		{"timeout", "read driver usb confirm read install probe", true},
	} {
		t.Run(test.scenario, func(t *testing.T) {
			ctx, cancel := context.WithCancel(t.Context())
			defer cancel()
			f := &setupFixture{T: t, scenario: test.scenario, cancel: cancel,
				target: agent.Target{Public: "22222222-2222-4222-9222-555555555555", Serial: serialNumber, Device: "rosli"}}
			if test.scenario == "new" {
				f.target.Serial = ""
			}
			err := f.flow().run(ctx, grantID, grantSecret)
			if (err != nil) != test.failure || strings.Join(f.trace, " ") != test.want {
				t.Fatalf("unexpected result %v, trace %v", err, f.trace)
			}
			if err != nil && strings.Contains(err.Error(), grantSecret) {
				t.Fatal("exposed grant")
			}
			if (test.scenario == "start" || test.scenario == "timeout" || test.scenario == "mismatch") && !errors.Is(err, unconfirmed) {
				t.Fatal("uncertain activation must not be reported as a definitive failure")
			}
		})
	}
}

func TestVersionGrantRoutesOnlyToReplacement(t *testing.T) {
	for _, scenario := range []string{"pending", "version"} {
		f := &setupFixture{T: t, target: agent.Target{Restore: true, Serial: serialNumber, Device: "rosli", Public: grantID}, scenario: scenario}
		s := f.flow()
		count := 0
		s.manageService = func(_ context.Context, id, secret string, target agent.SetupTarget) (setupPage, error) {
			if id != grantID || secret != grantSecret || target.Target != f.target {
				t.Fatal("wrong installation")
			}
			count++
			return installedVersion("1.0.2"), nil
		}
		err := s.run(context.Background(), grantID, grantSecret)
		if (scenario == "pending") != (err == changeBusy) || count > 1 || (count == 1) != (scenario == "version") || strings.Join(f.trace, ",") != "read" {
			t.Fatal(scenario, count, err, f.trace)
		}
	}
}
