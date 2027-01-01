package main

import (
	"context"
	"time"

	"github.com/annv1980/rosli-atol-agent/windows/internal/agent"
)

// Asking the idle worker to yield is only a hint. Exclusive ownership and
// the original enrollment must both be verified before touching the port.
func readExclusive(ctx context.Context, current agent.Access, reserve func() func(), pause func(func()), load func() (agent.Access, error), identify func(string) (string, string)) (string, string) {
	until := time.Now().Add(15 * time.Second)
	for ctx.Err() == nil && time.Now().Before(until) {
		release := reserve()
		if release == nil && pause != nil {
			pause(func() { release = reserve() })
			pause = nil
		}
		if release != nil {
			defer release()
			saved, err := load()
			if err != nil || current != saved {
				return "", "wrong_device"
			}
			if ctx.Err() == nil && time.Now().Before(until) {
				return identify("")
			}
			break
		}
		select {
		case <-ctx.Done():
			return "", "device_busy"
		case <-time.After(100 * time.Millisecond):
		}
	}
	return "", "device_busy"
}
