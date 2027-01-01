// Package windowsservice runs an ATOL worker under the Windows Service Control Manager.
package windowsservice

import (
	"context"
	"time"

	"github.com/annv1980/rosli-atol-agent/windows/internal/agent"
	"golang.org/x/sys/windows/svc"
)

// Worker reports whether it finished without an initialization failure.
type Worker func(context.Context, agent.ServiceControls) bool

func (runWorker Worker) Execute(_ []string, controls <-chan svc.ChangeRequest, status chan<- svc.Status) (bool, uint32) {
	status <- svc.Status{State: svc.StartPending}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	done := make(chan bool, 1)
	requests := agent.NewServiceControls()
	go func() { done <- runWorker(ctx, requests) }()
	running := svc.Status{State: svc.Running, Accepts: svc.AcceptStop | svc.AcceptShutdown}
	status <- running
	pulseTimer := time.NewTicker(time.Second)
	defer pulseTimer.Stop()
	for {
		select {
		case <-pulseTimer.C:
			pulse()
		case ok := <-done:
			status <- svc.Status{State: svc.StopPending}
			if !ok {
				return true, 1
			}
			return false, 0
		case change, open := <-controls:
			if !open || change.Cmd == svc.Stop || change.Cmd == svc.Shutdown {
				// Publishing status can block. Close the work context first.
				cancel()
				status <- svc.Status{State: svc.StopPending, WaitHint: 5000}
				<-done
				return false, 0
			}
			onControl(change.Cmd, requests, cancel)
			if change.Cmd == svc.Interrogate {
				status <- running
			}
		}
	}
}
