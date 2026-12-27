//go:build atol_native

// Stand-only service. SCM is the only supported entry point.
package main

import (
	"context"
	"os"

	"github.com/annv1980/rosli-atol-agent/internal/hardware"
	"golang.org/x/sys/windows/svc"
)

type service struct{}

func (service) Execute(_ []string, controls <-chan svc.ChangeRequest, status chan<- svc.Status) (bool, uint32) {
	status <- svc.Status{State: svc.StartPending}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	done := make(chan bool, 1)
	go func() { done <- runWorker(ctx) }()
	running := svc.Status{State: svc.Running, Accepts: svc.AcceptStop | svc.AcceptShutdown}
	status <- running
	for {
		select {
		case ok := <-done:
			status <- svc.Status{State: svc.StopPending}
			if !ok {
				return true, 1
			}
			return false, 0
		case change, open := <-controls:
			if !open || change.Cmd == svc.Stop || change.Cmd == svc.Shutdown {
				status <- svc.Status{State: svc.StopPending, WaitHint: 5000}
				cancel()
				<-done
				return false, 0
			}
			if change.Cmd == svc.Interrogate {
				status <- running
			}
		}
	}
}

func main() {
	if err := svc.Run(hardware.ServiceName, service{}); err != nil {
		os.Exit(1)
	}
}
