package agent

import (
	"errors"
	"net/http"
	"time"
)

// The public service and installer have no server. Refuse requests before
// DNS, even if a proxy is configured or another library changes net/http.
type offlineTransport struct{}

func (offlineTransport) RoundTrip(req *http.Request) (*http.Response, error) {
	if req.Body != nil {
		req.Body.Close()
	}
	return nil, errors.New("offline example: no server configured")
}

func NewCloud() Cloud {
	return SimulatedCloud(nil)
}

// SimulatedCloud attaches an in-memory test peer to this client only.
func SimulatedCloud(peer http.RoundTripper) Cloud {
	if peer == nil {
		peer = offlineTransport{}
	}
	return Cloud{&http.Client{
		Transport: peer,
		Timeout:   20 * time.Second,
		CheckRedirect: func(*http.Request, []*http.Request) error {
			return http.ErrUseLastResponse
		},
	}}
}
