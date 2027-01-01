package main

import (
	"context"
	"slices"
	"testing"

	"github.com/annv1980/rosli-atol-agent/windows/internal/agent"
)

func TestOnlyConfirmedBindingReachesConnectedPage(t *testing.T) {
	for _, scenario := range []string{"new", "existing", "decline", "driver", "cancel", "busy", "unclosed", "changed", "conflict", "start", "mismatch", "timeout"} {
		t.Run(scenario, func(t *testing.T) {
			ctx, cancel := context.WithCancel(t.Context())
			defer cancel()
			f := &setupFixture{T: t, scenario: scenario, cancel: cancel, target: agent.Target{Public: grantID, Device: "rosli", Serial: serialNumber}}
			if scenario == "new" {
				f.target.Serial = ""
			}
			s := f.flow()
			var pages []setupPage
			s.status = func(p setupPage) {
				pages = append(pages, p)
				last := f.trace[len(f.trace)-1]
				if p == installingPage && (last != "read" || f.reads != 2) || p == connectedPage && last != "probe" {
					t.Fatalf("premature stage after %v", f.trace)
				}
			}
			err := s.run(ctx, grantID, grantSecret)
			var want []setupPage
			switch scenario {
			case "existing", "new":
				want = []setupPage{installingPage, connectedPage}
				if err != nil {
					t.Fatal(err)
				}
			case "conflict", "start", "mismatch", "timeout":
				want = []setupPage{installingPage}
				if err == nil {
					t.Fatal("missing failure")
				}
			}
			if !slices.Equal(pages, want) {
				t.Fatalf("stages %v after %v", pages, f.trace)
			}
		})
	}
}

func TestVerifiedDriverNeedsNoConsentForNewDevice(t *testing.T) {
	var events []string
	d := driverSetup{
		consent: func(p setupPage) bool { t.Fatal("unexpected confirmation"); return false },
		status: func(p setupPage) {
			if p != checkingPage {
				t.Fatal(p)
			}
			events = append(events, "show")
		},
		verify: func() error { events = append(events, "verify"); return nil },
	}
	if err := d.prepare(t.TempDir(), true); err != nil || !slices.Equal(events, []string{"show", "verify"}) {
		t.Fatal(err, events)
	}
}

func TestBusyPagesOfferNoConfirmation(t *testing.T) {
	for _, p := range []setupPage{connectingPage, checkingPage, waitingForDownload, installingPage, checkingPOSPage} {
		items := p.layout("1.0.0", func(_ int, text string) int { return len([]rune(text)) * 7 })
		indicator, exit := 0, 0
		for i, c := range items {
			if c.Role == busyBar {
				indicator++
			}
			if c.Role == cross {
				exit++
			}
			if c.Role.button() && c.Role != cross || selected(items, 1, uintptr(i+firstControl)) == accept {
				t.Fatalf("unexpected action on %s", p.Title)
			}
		}
		if exit != 1 || indicator != 1 {
			t.Fatal(p.Title, indicator, exit)
		}
	}
}

func TestConnectedPageCanOnlyClose(t *testing.T) {
	for _, page := range []setupPage{connectedPage, posReadyPage} {
		assertOnlyClose(t, page)
	}
}

func assertOnlyClose(t *testing.T, page setupPage) {
	t.Helper()
	items := page.layout("1.0.0", func(_ int, text string) int { return len([]rune(text)) * 7 })
	buttons := map[control]int{}
	for index, item := range items {
		if item.Role == busyBar {
			t.Fatal("progress indicator after binding")
		}
		if !item.Role.button() {
			continue
		}
		id := uintptr(firstControl + index)
		if item.Text != "Закрыть" || selected(items, id, 0) != item.Role || selected(items, 1, id) != item.Role {
			t.Fatal("unexpected action", item)
		}
		buttons[item.Role]++
	}
	if page.Action != "" || len(buttons) != 2 || buttons[cross] != 1 || buttons[accept] != 1 || selected(items, 2, 0) != dismiss {
		t.Fatal("expected a close button, caption cross and Escape")
	}
}

func TestProgressWaitsForPaintAndKeepsOneWindowUntilDismissed(t *testing.T) {
	var v progressView
	var pages []setupPage
	if !v.start(func(next <-chan setupPage, painted chan<- struct{}) {
		pages = append(pages, connectingPage)
		painted <- struct{}{}
		for page := range next {
			pages = append(pages, page)
			painted <- struct{}{}
			if !page.Busy {
				return
			}
		}
	}) || len(pages) != 1 {
		t.Fatal("first request before initial display")
	}
	if !v.update(checkingPOSPage) || !v.update(posReadyPage) || v.update(checkingPOSPage) {
		t.Fatal("lost update or new page after dismissal")
	}
	v.finish()
	if !slices.Equal(pages, []setupPage{connectingPage, checkingPOSPage, posReadyPage}) {
		t.Fatal(pages)
	}
}

func TestProgressExitsWithoutDeadlockOnCreationFailureOrEarlyDismissal(t *testing.T) {
	var v progressView
	if v.start(func(<-chan setupPage, chan<- struct{}) {}) || v.update(checkingPOSPage) {
		t.Fatal("creation failure was ignored")
	}
	if !v.start(func(_ <-chan setupPage, painted chan<- struct{}) { painted <- struct{}{} }) || v.update(installingPage) {
		t.Fatal("early dismissal must not block subsequent prompts")
	}
	shown := v.start(func(next <-chan setupPage, painted chan<- struct{}) {
		painted <- struct{}{}
		<-next
	})
	v.finish()
	v.finish()
	if !shown {
		t.Fatal("missing replacement window")
	}
}

func TestProgressCannotAcknowledgeAFailedRepaint(t *testing.T) {
	var v progressView
	defer v.finish()
	if !v.start(func(next <-chan setupPage, painted chan<- struct{}) {
		painted <- struct{}{}
		<-next // The native window closed before drawing the new controls.
	}) || v.update(posReadyPage) {
		t.Fatal("a failed repaint must allow a separate result dialog")
	}
}

func TestServiceResultFollowsUnlockAndNeverConfirmsAnError(t *testing.T) {
	for _, test := range []struct {
		name   string
		page   setupPage
		result error
	}{
		{"start", requestSent, nil},
		{"reconnect", reconnectAccepted, nil},
		{"version", installedVersion("1.0.2"), nil},
		{"rollback", installedVersion("1.0.1"), nil},
		{"cancel", requestSent, cancelled},
		{"unknown start", requestSent, startUnknown},
		{"lost reconnect", reconnectAccepted, reconnectUnknown},
		{"lost replacement", installedVersion("1.0.2"), changeUnknown},
	} {
		t.Run(test.name, func(t *testing.T) {
			f := &setupFixture{T: t, target: agent.Target{Restore: true, Serial: serialNumber, Device: "rosli", Public: grantID}}
			s := f.flow()
			locked, shown := false, 0
			action := func() (setupPage, error) {
				locked = true
				defer func() { locked = false }()
				return test.page, test.result
			}
			if test.page != requestSent && test.page != reconnectAccepted {
				f.scenario = "version"
			}
			s.manageService = func(_ context.Context, _, _ string, target agent.SetupTarget) (setupPage, error) {
				if !target.Restore || target.ChangeVersion != (f.scenario == "version") {
					t.Fatal("wrong helper")
				}
				return action()
			}
			s.status = func(p setupPage) {
				shown++
				if locked || p != test.page || test.result != nil || p.Action != "" {
					t.Fatal("result before unlock or without confirmation")
				}
			}
			err := s.run(t.Context(), grantID, grantSecret)
			want := test.result
			if want == cancelled {
				want = nil
			}
			if err != want || shown > 1 || (shown == 1) != (test.result == nil) {
				t.Fatal("unexpected service result", shown, err)
			}
		})
	}
}
