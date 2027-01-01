package agent

import (
	"bytes"
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"regexp"
	"time"
)

const maxExchange = 262144
const Version = "1.0.8"

// ReceiptContract covers per-receipt claims, service_copy_check, service_copy_fd and copy_digest.
const ReceiptContract = "claim-copy-v1"

var Package = "EXAMPLE-PACKAGE/atol-service-v1/" + Version + "/END"

var errResponse = errors.New("invalid response")
var uuid = regexp.MustCompile("^[a-f0-9]{8}-[a-f0-9]{4}-[a-f0-9]{4}-[a-f0-9]{4}-[a-f0-9]{12}$")
var key = regexp.MustCompile("^[a-f0-9]{64}$")
var serial = regexp.MustCompile("^[0-9]{1,30}$")
var device = regexp.MustCompile("^[A-Za-z0-9_-]{1,16}$")

type object = map[string]any
type Access struct {
	ID, Secret, Public, Serial, Device, Token string
}

func (a Access) Valid() bool {
	return uuid.MatchString(a.ID) && uuid.MatchString(a.Public) && serial.MatchString(a.Serial) && device.MatchString(a.Device) && key.MatchString(a.Secret) && key.MatchString(a.Token)
}

// A reissued setup can refresh the expiring grant but never the service key,
// the connection, the USB identity or the journal's device id.
func (a Access) Renew(next Access) (Access, bool) {
	if !a.Valid() || !next.Valid() || a.Public != next.Public || a.Device != next.Device || a.Serial != next.Serial {
		return a, false
	}
	a.ID, a.Secret = next.ID, next.Secret
	return a, true
}

type Target struct {
	Restore bool   `json:"restore,omitempty"`
	Public  string `json:"public_id"`
	Serial  string `json:"serial_number"`
	Device  string `json:"device_id"`
}
type Command struct {
	paired     bool       // local only, set after matching the state and the durable intent
	check      *intent    // local child only, never populated by the exchange decoder
	ID         string     `json:"id"`
	Action     string     `json:"action"`
	Device     string     `json:"device_id"`
	Serial     string     `json:"serial_number,omitempty"`
	DocumentID string     `json:"service_document_id,omitempty"`
	Expires    *time.Time `json:"expires_at,omitempty"`
	Request    *struct {
		UUID  string   `json:"uuid"`
		Tasks []object `json:"request"`
	} `json:"request,omitempty"`
	CopyFD     int              `json:"service_copy_fd,omitempty"`
	Model      *correctionTrial `json:"model_proof,omitempty"`
	Guard      *Guard           `json:"service_guard,omitempty"`
	Correction *struct {
		Serial, FN string
		Shift      int
		FD         int `json:"last_fd"`
	} `json:"correction_guard,omitempty"`
}
type Guard struct {
	CopyDigest   string `json:"copy_digest,omitempty"`
	FN           string `json:"fn_number"`
	Registration string `json:"registration_number"`
	Shift        *int   `json:"shift_number"`
	FD           *int   `json:"last_check_number"`
}
type Reply struct {
	JournalError int    `json:"service_journal_error,omitempty"`
	Stop         string `json:"service_stop,omitempty"`
	ID           string `json:"id"`
	Error        string `json:"error,omitempty"`
	Data         object `json:"data,omitempty"`
}
type exchange struct {
	requestID string    // local ID of this poll, never read from a reply
	Wake      *bool     `json:"service_wake,omitempty"`
	StopAck   string    `json:"stop_ack,omitempty"`
	Serial    string    `json:"service_serial"`
	Commands  []Command `json:"commands"`
}
type Cloud struct{ client *http.Client }

// Source builds have no server. Refuse every real request before DNS, even
// with an HTTP proxy. Tests supply a synthetic RoundTripper in this package.
type offlineTransport struct{}

func (offlineTransport) RoundTrip(*http.Request) (*http.Response, error) {
	return nil, errors.New("offline example: no server configured")
}

func NewCloud() Cloud {
	return Cloud{&http.Client{Transport: offlineTransport{}, Timeout: 20 * time.Second, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}}
}

// SimulatedCloud attaches a test peer to just this instance. Never replace
// the process-wide transport or fall back to a real network on nil.
func SimulatedCloud(peer http.RoundTripper) Cloud {
	c := NewCloud()
	if peer != nil {
		c.client.Transport = peer
	}
	return c
}

func decode(raw []byte, out any) error {
	d := json.NewDecoder(bytes.NewReader(raw))
	d.DisallowUnknownFields()
	if len(raw) > maxExchange || d.Decode(out) != nil || d.Decode(new(any)) != io.EOF {
		return errResponse
	}
	return nil
}
func (c Cloud) post(ctx context.Context, path string, body object, out any) int {
	api := endpoint(Environment())
	if api == "" {
		return 0
	}
	data, err := json.Marshal(body)
	if err != nil || len(data) > maxExchange {
		return 0
	}
	req, err := http.NewRequestWithContext(ctx, "POST", api+path, bytes.NewReader(data))
	if err != nil {
		return 0
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Accept", "application/json")
	r, err := c.client.Do(req)
	if err != nil {
		return 0
	}
	defer r.Body.Close()
	if r.StatusCode != 200 {
		return r.StatusCode
	}
	raw, err := io.ReadAll(io.LimitReader(r.Body, maxExchange+1))
	if err != nil || decode(raw, out) != nil {
		return 0
	}
	return 200
}

// Only these two routes carry credentials. The caller supplies identifiers,
// never an origin, path or version from a handoff or a server response.
func (c Cloud) postAccess(ctx context.Context, id, secret string, body object, out any) int {
	if !uuid.MatchString(id) || !key.MatchString(secret) {
		return 0
	}
	body["secret"], body["service_version"] = secret, Version
	return c.post(ctx, "installations/"+id+"/access", body, out)
}

func (c Cloud) postExchange(ctx context.Context, a Access, body object, out any) int {
	if !uuid.MatchString(a.Public) {
		return 0
	}
	body["service_serial"], body["token"] = a.Serial, a.Token
	return c.post(ctx, a.Public+"/exchange", body, out)
}

func (c Cloud) Read(ctx context.Context, id, secret string) (Target, bool) {
	var result Target
	ok := c.postAccess(ctx, id, secret, object{}, &result) == 200
	return result, ok && (!result.Restore || result.Serial != "") && uuid.MatchString(result.Public) && device.MatchString(result.Device) && (result.Serial == "" || serial.MatchString(result.Serial))
}
func (c Cloud) Report(ctx context.Context, id, secret, reason string) {
	c.postAccess(ctx, id, secret, object{"failure": reason}, &struct{ Completed bool }{})
}
func (c Cloud) bind(ctx context.Context, a Access) bool {
	var r struct {
		Completed bool
		Public    string `json:"public_id"`
		Serial    string `json:"service_serial"`
	}
	status := c.postAccess(ctx, a.ID, a.Secret, object{"complete": true, "serial_number": a.Serial,
		"service_key_hash": fmt.Sprintf("%x", sha256.Sum256([]byte(a.Token)))}, &r)
	return status == 200 && r.Completed && r.Public == a.Public && r.Serial == a.Serial
}
func (c Cloud) poll(ctx context.Context, a Access, probe bool, results []Reply) (exchange, int) {
	var r exchange
	wait, _ := ctx.Value(commandWaitKey{}).(*commandWait)
	body := object{"results": results, "service_probe": probe}
	if !probe {
		r.requestID = rand.Text()
		body["service_request_id"] = r.requestID
		if c.model() != nil {
			body["service_model"] = true
		} else {
			body["service_copy_check"] = true
			slot, _ := ctx.Value(childSlotKey{}).(*childSlot)
			if slot != nil && (slot.exchange == nil || slot.standby != nil) {
				body["service_single_session"] = true
				if wait != nil && len(results) == 0 && slot.progress == nil {
					body["service_wait"] = true
				}
			}
			if slot != nil && slot.progress != nil && slot.progress.ID == slot.id {
				body["service_print_progress"] = slot.progress
			}
		}
	}
	status := c.postExchange(ctx, a, body, &r)
	if status == 200 && (r.Serial != a.Serial || r.Commands == nil || len(r.Commands) > 1 || (probe && len(r.Commands) > 0)) {
		return exchange{}, 0
	}
	if status == 200 {
		if len(results) == 1 && results[0].Stop != "" {
			if r.StopAck != results[0].ID || len(r.Commands) != 0 {
				return exchange{}, 0
			}
		} else if r.StopAck != "" {
			return exchange{}, 0
		}
		if r.Wake != nil {
			if body["service_wait"] != true || len(r.Commands) != 0 {
				return exchange{}, 0
			}
			wait.wake = r.Wake
		}
	}
	return r, status
}
func (c Cloud) Bound(ctx context.Context, a Access) bool {
	_, status := c.poll(ctx, a, true, []Reply{})
	return status == 200
}
