// Package relay executes one connection's commands sequentially. The server
// owns dispatch, recovery after restart and all fiscal decisions.
package relay

import (
	"bytes"
	"context"
	"crypto/tls"
	"crypto/x509"
	"encoding/json"
	"io"
	"net/http"
	"regexp"
	"time"
)

const (
	maxExchange   = 262144
	maxCommands   = 10
	maxCloudReply = 1 << 20
)

var (
	uuidPattern   = regexp.MustCompile(`^[0-9a-f]{8}(-[0-9a-f]{4}){3}-[0-9a-f]{12}$`)
	devicePattern = regexp.MustCompile(`^[A-Za-z0-9_-]{1,16}$`)
	serialPattern = regexp.MustCompile(`^[0-9]{1,30}$`)
)

type Connection struct {
	ExchangeURL, Token string

	Serial string
}

type command struct {
	ID      string           `json:"id"`
	Action  string           `json:"action"`
	Device  string           `json:"device_id"`
	Serial  string           `json:"serial_number,omitempty"`
	Expires *time.Time       `json:"expires_at,omitempty"`
	Guard   *correctionGuard `json:"correction_guard,omitempty"`
	Request *taskRequest     `json:"request,omitempty"`
}

type reply struct {
	ID    string `json:"id"`
	Data  object `json:"data,omitempty"`
	Error string `json:"error,omitempty"`
}

type relay struct {
	conn    Connection
	http    *http.Client
	pending []reply
}

func newRelay(conn Connection) *relay {
	return &relay{conn: conn, pending: []reply{},
		http: &http.Client{Timeout: 15 * time.Second, Transport: &http.Transport{DisableCompression: true},
			CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}}
}

func (r *relay) exchangeWith(ctx context.Context, process func(context.Context, []command)) bool {
	payload, err := json.Marshal(struct {
		Token   string  `json:"token"`
		Results []reply `json:"results"`
	}{r.conn.Token, r.pending})
	if err != nil || len(payload) > maxExchange {
		return false
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, r.conn.ExchangeURL, bytes.NewReader(payload))
	if err != nil {
		return false
	}
	req.Header.Set("Accept", "application/json")
	req.Header.Set("Content-Type", "application/json")
	res, err := r.http.Do(req)
	if err != nil {
		return true
	}
	defer res.Body.Close()
	if res.StatusCode == 401 || res.StatusCode == 403 {
		return false
	}
	if res.StatusCode != 200 {
		return true
	}
	raw, err := io.ReadAll(io.LimitReader(res.Body, maxCloudReply+1))
	if err != nil || len(raw) > maxCloudReply {
		return true
	}
	commands, valid := parseCommands(raw)
	if !valid {
		return true
	}
	process(ctx, commands)
	return true
}

func parseCommands(raw []byte) ([]command, bool) {
	var body struct {
		Commands []command `json:"commands"`
	}
	if json.Unmarshal(raw, &body) != nil || body.Commands == nil || len(body.Commands) > maxCommands {
		return nil, false
	}
	seen := map[string]bool{}
	for _, cmd := range body.Commands {
		if seen[cmd.ID] || !uuidPattern.MatchString(cmd.ID) || !devicePattern.MatchString(cmd.Device) {
			return nil, false
		}
		seen[cmd.ID] = true
		switch cmd.Action {
		case "inventory", "state", "submit", "test_print", "result":
		default:
			return nil, false
		}
	}
	return body.Commands, true
}

func newTrainingRelay(conn Connection, roots *x509.CertPool) *relay {
	r := newRelay(conn)
	r.http.Transport.(*http.Transport).TLSClientConfig = &tls.Config{RootCAs: roots, MinVersion: tls.VersionTLS12}
	return r
}

// RawMessage preserves decimal amounts and item quantities as issued by Laravel.
type taskRequest struct {
	UUID  string            `json:"uuid"`
	Tasks []json.RawMessage `json:"request"`
}

type correctionGuard struct {
	Serial string `json:"serial"`
	FN     string `json:"fn"`
	Shift  int    `json:"shift"`
	LastFD int    `json:"last_fd"`
}
