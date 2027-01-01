package main

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestDriverSetup(t *testing.T) {
	missing := os.ErrNotExist
	other := errors.New("other version")
	for _, tc := range []struct {
		name   string
		first  bool
		checks []error
		stop   string
		want   string
		fail   bool
	}{
		{"new verified", true, []error{nil}, "", "check", false},
		{"existing verified", false, []error{nil}, "", "check", false},
		{"decline setup", true, []error{missing}, "consent", "check consent", true},
		{"decline driver", false, []error{missing}, "consent", "check consent", true},
		{"different driver", false, []error{other}, "", "check", true},
		{"unreadable driver", false, []error{os.ErrPermission}, "", "check", true},
		{"install new", true, []error{missing, missing, nil}, "", "check consent download check install check", false},
		{"install existing", false, []error{missing, missing, nil}, "", "check consent download check install check", false},
		{"already installed during download", false, []error{missing, nil}, "", "check consent download check", false},
		{"another driver appeared", false, []error{missing, other}, "", "check consent download check", true},
		{"download failed", true, []error{missing}, "download", "check consent download", true},
		{"installation failed", true, []error{missing, missing}, "install", "check consent download check install", true},
		{"driver still missing", true, []error{missing, missing, missing}, "", "check consent download check install check", true},
		{"wrong file installed", true, []error{missing, missing, other}, "", "check consent download check install check", true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			root := t.TempDir()
			checks := tc.checks
			var calls []string
			var downloaded string
			step := func(name string) error {
				calls = append(calls, name)
				if tc.stop == name {
					return errors.New("fake failure")
				}
				return nil
			}
			d := driverSetup{
				consent: func(page setupPage) bool {
					if page.link(terms) != "https://integration.atol.ru/eula/" || page.Prototype != tc.first {
						t.Fatal("missing license")
					}
					return step("consent") == nil
				},
				verify: func() error {
					step("check")
					if len(checks) == 0 {
						t.Fatal("unexpected driver check")
					}
					next := checks[0]
					checks = checks[1:]
					return next
				},
				download: func(target string) error {
					if filepath.Dir(filepath.Dir(target)) != root {
						t.Fatal("unexpected download location")
					}
					downloaded = target
					if err := os.WriteFile(target, []byte("synthetic"), 0600); err != nil {
						t.Fatal(err)
					}
					return step("download")
				},
				execute: func(target string) error {
					if downloaded == "" || target != downloaded {
						t.Fatal("unexpected installer")
					}
					return step("install")
				},
			}
			err := d.prepare(root, tc.first)
			if (err != nil) != tc.fail || errors.Is(err, cancelled) != (tc.stop == "consent") || len(checks) != 0 || strings.Join(calls, " ") != tc.want {
				t.Fatalf("calls=%v err=%v, expected %q fail=%v", calls, err, tc.want, tc.fail)
			}
			if entries, err := os.ReadDir(root); err != nil || len(entries) != 0 {
				t.Fatalf("temporary files left: %v %v", entries, err)
			}
		})
	}
}
