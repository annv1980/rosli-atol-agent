package main

import (
	"context"
	"time"
)

type workerState uint8

const (
	workerRunning workerState = iota
	workerChanging
	workerStopped
)

// SCM may still report the old PID after its process handle is signalled.
// Do not issue Start twice, even if an earlier Start is not reflected yet.
func awaitWorker(ctx context.Context, old uint32, requested bool, query func() (workerState, uint32, error), start func() error) (uint32, error) {
	limit, cancel := context.WithTimeout(ctx, 35*time.Second)
	defer cancel()
	for limit.Err() == nil {
		state, pid, err := query()
		if err != nil {
			return 0, err
		}
		switch state {
		case workerRunning:
			if pid != 0 && pid != old {
				return pid, nil
			}
		case workerChanging:
		case workerStopped:
			if !requested {
				requested = true
				if err := start(); err != nil {
					return 0, err
				}
			}
		default:
			return 0, queryUnknown
		}
		select {
		case <-limit.Done():
			return 0, limit.Err()
		case <-time.After(150 * time.Millisecond):
		}
	}
	return 0, limit.Err()
}
