package agent

import (
	"bytes"
	"context"
	"io"
	"net/http"
	"sync"
)

// An ordinary poll can reserve a job. While dialing, even a retried
// request must ask the worker before giving net/http its first body byte.
type pollBody struct {
	io.ReadCloser
	begin func() error
}

func (b pollBody) Read(dst []byte) (int, error) {
	if err := b.begin(); err != nil {
		return 0, err
	}
	return b.ReadCloser.Read(dst)
}

func gatePoll(r *http.Request) (<-chan chan bool, func()) {
	first := make(chan chan bool)
	finished := make(chan struct{})
	ctx := r.Context()
	begin := sync.OnceValue(func() error {
		admit := make(chan bool, 1)
		select {
		case first <- admit:
			select {
			case ok := <-admit:
				if !ok {
					return errResponse
				}
			case <-ctx.Done():
			}
		case <-finished:
			return errResponse
		case <-ctx.Done():
		}
		return ctx.Err()
	})
	r.Body = pollBody{r.Body, begin}
	replay := r.GetBody
	r.GetBody = func() (io.ReadCloser, error) {
		body, err := replay()
		if err != nil {
			return nil, err
		}
		return pollBody{body, begin}, nil
	}
	return first, func() { close(finished) }
}

type pollResponseBody struct {
	io.ReadCloser
	cancel context.CancelFunc
}

func (b pollResponseBody) Close() error {
	defer b.cancel()
	return b.ReadCloser.Close()
}

type pollResponse struct {
	response *http.Response
	err      error
}

// A binding probe neither leases work nor sends results, so the worker
// can accept link requests through the final byte of this response only.
func (s serviceTransport) exchange(r *http.Request, stage pollStage) pollResponse {
	resp, err := s.next.RoundTrip(r)
	if (stage == bindingProbe || s.activity != nil) && err == nil && resp != nil && resp.StatusCode == http.StatusOK && resp.Body != nil {
		body, readErr := io.ReadAll(io.LimitReader(resp.Body, maxExchange+1))
		resp.Body.Close()
		if readErr != nil {
			return pollResponse{err: readErr}
		}
		if stage == idlePoll && s.activity != nil {
			var batch exchange
			if decode(body, &batch) == nil && batch.Commands != nil && len(batch.Commands) == 0 {
				s.activity.Idle()
			}
		}
		resp.Body = io.NopCloser(bytes.NewReader(body))
	}
	return pollResponse{resp, err}
}

// The original worker handles controls while waiting for the network.
// Once a work poll starts sending, wait solely for the original result.
func (s serviceTransport) dispatch(req *http.Request, stage pollStage) (*http.Response, error) {
	ctx, cancel := context.WithCancel(req.Context())
	r := req.WithContext(ctx)
	var first <-chan chan bool
	if stage == idlePoll {
		beforeSend, finish := gatePoll(r)
		defer finish()
		first = beforeSend
	}
	done := make(chan pollResponse, 1)
	go func() { done <- s.exchange(r, stage) }()
	controls := s.link
	for {
		select {
		case admit := <-first:
			controls = nil
			admit <- s.activity == nil || s.activity.Begin(ctx)
		case control := <-controls:
			control.run(ctx, func() {
				releaseStandby(ctx)
				cancel()
				s.renew()
			})
		case v := <-done:
			if ctx.Err() != nil {
				v.err = ctx.Err()
			}
			if v.err == nil && v.response != nil && v.response.Body != nil {
				v.response.Body = pollResponseBody{v.response.Body, cancel}
				return v.response, nil
			}
			cancel()
			if v.response != nil && v.response.Body != nil {
				v.response.Body.Close()
			}
			if v.err == nil {
				v.err = errResponse
			}
			return nil, v.err
		}
	}
}
