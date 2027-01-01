package agent

import (
	"context"
	"io"
	"net"
	"net/http"
	"strings"
	"testing"
	"testing/synctest"
	"time"
)

// Real net/http, with only DialContext replaced. No DNS, sockets or hardware.
func TestReconnectDuringBlockedHTTPDial(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		controls := NewServiceControls()
		a := sampleAccess()
		c := NewCloud()
		dialing, release := make(chan struct{}), make(chan struct{})
		tr := &http.Transport{DialContext: func(context.Context, string, string) (net.Conn, error) {
			close(dialing)
			<-release
			return nil, io.EOF
		}}
		c.client.Transport = serviceTransport{next: tr, link: controls.link, endpoint: api + a.Public + "/exchange"}
		done := make(chan int, 1)
		go func() { _, status := c.poll(t.Context(), a, false, []Reply{}); done <- status }()
		<-dialing
		controls.QueueLink(func(renew func()) { renew() })
		select {
		case status := <-done:
			if status != 0 {
				t.Error("cancelled poll was accepted")
			}
		case <-time.After(IdleResponseWindow):
			t.Error("worker did not detach from dial")
		}
		close(release)
	})
}

type probeReader struct {
	ctx     context.Context
	started chan struct{}
}

func (r probeReader) Read([]byte) (int, error) {
	close(r.started)
	<-r.ctx.Done()
	return 0, io.EOF
}

func TestLinkRenewalWaitsForTheOriginalHTTPCall(t *testing.T) {
	for _, stage := range []string{"probe body", "sent poll", "delivery"} {
		t.Run(stage, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				controls := NewServiceControls()
				started, release, done := make(chan struct{}), make(chan struct{}), make(chan struct{})
				a := sampleAccess()
				c := NewCloud()
				tr := transport(func(r *http.Request) (*http.Response, error) {
					_, err := io.ReadAll(r.Body)
					if err != nil {
						return nil, err
					}
					if stage == "probe body" {
						return &http.Response{StatusCode: 200, Body: io.NopCloser(probeReader{r.Context(), started})}, nil
					}
					close(started)
					select {
					case <-r.Context().Done():
						t.Error("interrupted a dispatched poll or delivery")
					case <-release:
					}
					return &http.Response{StatusCode: 200, Body: io.NopCloser(strings.NewReader("{}"))}, nil
				})
				c.client.Transport = serviceTransport{next: tr, link: controls.link, endpoint: api + a.Public + "/exchange"}
				pending := []Reply{}
				if stage == "delivery" {
					pending = []Reply{{ID: sale(t).ID}}
				}
				go func() { defer close(done); c.poll(t.Context(), a, stage == "probe body", pending) }()
				<-started
				acknowledged := false
				controls.QueueLink(func(renew func()) { acknowledged = true; renew() })
				synctest.Wait()
				select {
				case <-done:
					if stage != "probe body" || !acknowledged {
						t.Error("unexpected completion")
					}
				default:
					if stage == "probe body" || acknowledged {
						t.Error("wrong control boundary")
					}
				}
				close(release)
				<-done
			})
		})
	}
}
