package main

import (
	"context"
	"os"
	"path/filepath"

	"github.com/annv1980/rosli-atol-agent/windows/internal/agent"
	"github.com/annv1980/rosli-atol-agent/windows/internal/windowsservice"
	"golang.org/x/sys/windows/svc"
)

func main() {
	if !windowsservice.Authorized() {
		os.Exit(1)
	}
	if len(os.Args) == 2 && os.Args[1] == "--usb" {
		path, err := os.Executable()
		if err != nil {
			os.Exit(1)
		}
		activity, err := windowsservice.OpenActivity(path, true, nil)
		if err != nil {
			os.Exit(1)
		}
		defer activity.Close()
		agent.Child(agent.Journal{Dir: filepath.Join(filepath.Dir(path), windowsservice.JournalDir)})
		return
	}
	if len(os.Args) != 1 || svc.Run(windowsservice.Name, windowsservice.Worker(run)) != nil {
		os.Exit(1)
	}
}

func run(ctx context.Context, requests agent.ServiceControls) bool {
	path, err := os.Executable()
	if err != nil {
		return false
	}
	dir := filepath.Dir(path)
	load := func() (agent.Access, error) { return windowsservice.Load(dir) }
	a, err := load()
	if err != nil {
		return false
	}
	journal := filepath.Join(dir, windowsservice.JournalDir)
	info, err := os.Lstat(journal)
	if err != nil || !info.IsDir() {
		return false
	}
	j := agent.Journal{Dir: journal}
	activity, err := windowsservice.OpenActivity(path, false, func(ctx context.Context) bool {
		return windowsservice.AwaitCheck(ctx, dir, a, j)
	})
	if err != nil {
		return false
	}
	defer activity.Close()
	requests.Activity = activity
	agent.NewCloud().RunControlled(ctx, a, j, agent.Invoke, load, requests)
	return ctx.Err() != nil
}
