package agent

import (
	"net/http"
	"net/url"
	"strings"
	"testing"
)

func TestPublicBuildHasNoServer(t *testing.T) {
	for _, name := range []string{"production", "staging", "local"} {
		u, err := url.Parse(endpoint(name))
		if err != nil || u.Scheme != "https" || !strings.HasSuffix(u.Host, ".example.invalid") || u.User != nil {
			t.Fatalf("unexpected destination for %s", name)
		}
	}
	for _, c := range []Cloud{NewCloud(), SimulatedCloud(nil)} {
		if _, ok := c.client.Transport.(offlineTransport); !ok {
			t.Fatal("default transport must refuse requests before DNS")
		}
		if _, err := c.client.Get(expectedAPI); err == nil {
			t.Fatal("offline client succeeded")
		}
	}
}

func TestSimulatedPeerIsNotShared(t *testing.T) {
	seen := 0
	peer := SimulatedCloud(transport(func(*http.Request) (*http.Response, error) {
		seen++
		return nil, errResponse
	}))
	peer.client.Get(expectedAPI)
	NewCloud().client.Get(expectedAPI)
	if seen != 1 {
		t.Fatalf("peer received %d calls", seen)
	}
}
