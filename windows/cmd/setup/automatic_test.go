package main

import (
	"strings"
	"testing"

	"github.com/annv1980/rosli-atol-agent/windows/internal/agent"
)

func TestNoAutomaticChoiceAmongTwoPhysicalDevices(t *testing.T) {
	parent := "USB\\VID_2912&PID_0005\\A"
	second := "USB\\VID_2912&PID_0005\\B"
	interfaces := []string{"USB\\VID_2912&PID_0005&MI_00\\A", "USB\\VID_2912&PID_0005&MI_01\\A"}
	if singleAtolParent(append(interfaces, strings.ToLower(parent))) != parent ||
		singleAtolParent(interfaces) != "" || singleAtolParent([]string{parent, second}) != "" {
		t.Fatal("ambiguous device identity")
	}
	calls := 0
	identify := func(string) (string, string) { calls++; return serialNumber, "" }
	if _, why := verifyUSB("", func() string { return "" }, identify); why == "" || calls != 0 {
		t.Fatal("unexpected access to USB")
	}
	if _, why := verifyUSB("", func() string {
		if calls == 0 {
			return parent
		}
		return second
	}, identify); why != "wrong_device" {
		t.Fatal("changed USB")
	}
	if s, why := verifyUSB(serialNumber, func() string { return parent }, identify); why != "" || s != serialNumber {
		t.Fatal("single register")
	}
}

func TestWaitForPOSAndLeaveExistingServiceAlone(t *testing.T) {
	for _, test := range []struct {
		scenario, want string
		failed         bool
	}{
		{"fresh-pos", "read local driver usb read install probe pos", false},
		{"existing-pos", "read local probe pos", false},
		{"failed-pos", "read local probe pos", true},
	} {
		t.Run(test.scenario, func(t *testing.T) {
			f := &setupFixture{T: t, target: agent.Target{Public: grantID, Device: "rosli", Serial: serialNumber}, scenario: test.scenario}
			if test.scenario == "fresh-pos" {
				f.target.Serial = ""
			}
			flow := f.flow()
			flow.installedAccess = func(target agent.SetupTarget) (agent.Access, error) {
				f.trace = append(f.trace, "local")
				if !target.Installed {
					return agent.Access{}, nil
				}
				return agent.Access{Public: grantID, ID: grantID, Secret: strings.Repeat("b", 64),
					Device: "rosli", Serial: serialNumber, Token: strings.Repeat("d", 64)}, nil
			}
			success := false
			flow.status = func(p setupPage) {
				if p == connectedPage {
					t.Fatal("automatic setup must wait for the POS result")
				}
				if p == posReadyPage {
					if f.trace[len(f.trace)-1] != "pos" {
						t.Fatal("premature POS result")
					}
					success = true
				}
			}
			err := flow.run(t.Context(), grantID, grantSecret)
			if (err != nil) != test.failed || success == test.failed || strings.Join(f.trace, " ") != test.want {
				t.Fatalf("success=%v err=%v %v", success, err, f.trace)
			}
		})
	}
}
