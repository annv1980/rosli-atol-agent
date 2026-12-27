//go:build atol_native

package main

import (
	"context"
	"os"
	"path/filepath"
	"time"

	"github.com/annv1980/rosli-atol-agent/internal/hardware"
	"github.com/annv1980/rosli-atol-agent/internal/relay"
)

func loadNative() (string, hardware.Access, bool) {
	exe, err := os.Executable()
	if err != nil {
		return "", hardware.Access{}, false
	}
	dir := filepath.Dir(exe)
	a, err := hardware.Load(dir)
	return dir, a, err == nil && a.Session != nil && a.Session.Native != "" && a.Session.Roots(time.Now()) != nil
}

func init() {
	if len(os.Args) == 2 && os.Args[1] == "--atol-usb" {
		dir, access, ok := loadNative()
		if !ok {
			os.Exit(1)
		}
		s := access.Session
		relay.NativeChild(filepath.Join(dir, hardware.ResultFile), s.PublicID, s.Native, access.Serial, s.FNTag, s.Expires)
		os.Exit(0)
	}
}

func runWorker(ctx context.Context) bool {
	dir, access, ok := loadNative()
	if !ok {
		return false
	}
	file, err := os.OpenFile(filepath.Join(dir, hardware.ResultFile), os.O_RDWR|os.O_APPEND, 0)
	if err != nil {
		return false
	}
	defer file.Close()
	s := access.Session
	run, cancel := context.WithDeadline(ctx, time.Unix(s.Expires, 0))
	defer cancel()
	conn := relay.Connection{Serial: access.Serial,
		ExchangeURL: "https://" + s.Host + ":26733/api/v1/integrations/atol/" + s.PublicID + "/exchange", Token: s.Token}
	relay.RunNative(run, file, conn, s.Roots(time.Now()), s.PublicID, s.Native)
	<-ctx.Done()
	return true
}
