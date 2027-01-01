package agent

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"testing"
	"testing/synctest"
)

// Serve one command, then inspect each attempt to deliver that command's reply.
func commandExchange(t *testing.T, a Access, c Command, receive func(Reply) (*http.Response, error)) Cloud {
	t.Helper()
	raw, err := json.Marshal(exchange{Serial: a.Serial, Commands: []Command{c}})
	if err != nil {
		t.Fatal(err)
	}
	sent := false
	cloud := NewCloud()
	cloud.client.Transport = transport(func(req *http.Request) (*http.Response, error) {
		var body struct{ Results []Reply }
		if json.NewDecoder(req.Body).Decode(&body) != nil || body.Results == nil {
			t.Fatal("invalid request")
		}
		if !sent {
			if len(body.Results) != 0 {
				t.Fatal("unexpected pending work")
			}
			sent = true
			return response(http.StatusOK, string(raw))
		}
		if len(body.Results) != 1 || body.Results[0].ID != c.ID {
			t.Fatal("missing or unrelated reply")
		}
		return receive(body.Results[0])
	})
	cloud.client.Transport = (&claimPeer{}).serve(t, a, cloud.client.Transport)
	return cloud
}

// A single exchange must never interpret an HTTP error as an acknowledgement.
func TestRejectedStopStaysPendingUntilExplicitAcknowledgement(t *testing.T) {
	for _, code := range []int{http.StatusConflict, http.StatusUnprocessableEntity} {
		t.Run(fmt.Sprint(code), func(t *testing.T) {
			a := sampleAccess()
			c := sale(t)
			j := Journal{t.TempDir()}
			attempts := 0
			cloud := commandExchange(t, a, c, func(row Reply) (*http.Response, error) {
				attempts++
				if row.Stop != "unresolved_document" || row.Data != nil || row.Error != "" {
					t.Fatal("changed cause or receipt")
				}
				if attempts <= 3 {
					return response(code, "")
				}
				return response(200, fmt.Sprintf(`{"service_serial":"000123","commands":[],"stop_ack":"%s"}`, c.ID))
			})
			calls := 0
			pending, status := cloud.step(t.Context(), a, j, []Reply{}, func(_ context.Context, _ string, cmd Command) Reply {
				calls++
				if cmd.Action != "submit" || cmd.ID != c.ID {
					t.Fatal("wrong job")
				}
				return unknown(cmd.ID)
			})
			if status != 200 || len(pending) != 1 {
				t.Fatal("missing initial stop")
			}
			for range 3 {
				pending, status = cloud.step(t.Context(), a, j, pending, noDevice(t))
				if status != code || len(pending) != 1 || pending[0].Stop != "unresolved_document" {
					t.Fatal("unexpected ACK")
				}
			}
			pending, status = cloud.step(t.Context(), a, j, pending, noDevice(t))
			if status != 200 || len(pending) != 0 || calls != 1 || attempts != 4 {
				t.Fatal("incorrect delivery after rejection")
			}
		})
	}
}

func TestRunRejectedStopDoesNotHoldAnIndependentReceipt(t *testing.T) {
	for _, code := range []int{409, 422} {
		t.Run(fmt.Sprint(code), func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				a := sampleAccess()
				first, next := sale(t), sale(t)
				next.ID, next.Request.UUID = a.ID, a.ID
				j := Journal{t.TempDir()}
				ctx, cancel := context.WithCancel(t.Context())
				defer cancel()
				cloud := NewCloud()
				cloud.client.Timeout = 0 // The transport runs synchronously under the test clock.
				calls, firstIssued, secondIssued := 0, 0, 0
				cloud.client.Transport = transport(func(req *http.Request) (*http.Response, error) {
					calls++
					var body struct {
						Results []Reply
						Token   string
						Serial  string `json:"service_serial"`
						Probe   bool   `json:"service_probe"`
					}
					if json.NewDecoder(req.Body).Decode(&body) != nil || body.Token != a.Token || body.Serial != a.Serial || body.Probe != (calls == 1) {
						t.Fatal("missing authorization")
					}
					batch := exchange{Serial: a.Serial, Commands: []Command{}}
					switch calls {
					case 1, 2, 4, 7, 10, 12:
						if len(body.Results) != 0 {
							t.Fatalf("ordinary poll %d held by stop", calls)
						}
						switch calls {
						case 2:
							batch.Commands = []Command{first}
						case 4:
							batch.Commands = []Command{next}
						case 7:
							batch.Commands = []Command{resultOf(next)}
						case 12:
							cancel()
						}
					case 3, 6, 9, 11:
						if len(body.Results) != 1 || body.Results[0].ID != first.ID || body.Results[0].Stop != "unresolved_document" {
							t.Fatal("stop lost")
						}
						batch.StopAck = first.ID
						if calls != 11 {
							raw, _ := json.Marshal(batch)
							return response(code, string(raw))
						}
					case 5, 8:
						if len(body.Results) != 1 || body.Results[0].ID != next.ID || body.Results[0].Data["uuid"] != next.ID {
							t.Fatal("second receipt not delivered")
						}
					default:
						t.Fatal("unexpected exchange")
					}
					raw, err := json.Marshal(batch)
					if err != nil {
						t.Fatal(err)
					}
					return response(200, string(raw))
				})
				cloud.client.Transport = (&claimPeer{}).serve(t, a, cloud.client.Transport)
				cloud.Run(ctx, a, j, func(_ context.Context, s string, c Command) Reply {
					if c.Action != "submit" {
						t.Fatal("unexpected USB")
					}
					if c.ID == first.ID {
						firstIssued++
						return unknown(c.ID)
					}
					if c.ID != next.ID {
						t.Fatal("unknown receipt")
					}
					secondIssued++
					return perform(&fakeDevice{}, s, c)
				}, func() (Access, error) { return a, nil })
				if calls != 12 || firstIssued != 1 || secondIssued != 1 {
					t.Fatal("missing or duplicate command")
				}
				if r := (Journal{j.Dir}).execute(t.Context(), a, resultOf(first), noDevice(t)); r.Stop != "unresolved_document" {
					t.Fatal("lost original record after restart")
				}
			})
		})
	}
}

func TestOnlyRejectedStopsYieldOnConflictAndStayDistinct(t *testing.T) {
	var q deliveries
	j, access := Journal{t.TempDir()}, sampleAccess()
	for _, id := range []string{sale(t).ID, access.ID} {
		cmd := sale(t)
		cmd.ID, cmd.Request.UUID = id, id
		j.execute(t.Context(), access, cmd, func(context.Context, string, Command) Reply { return unknown(id) })
	}
	a := Reply{ID: sale(t).ID, Stop: "unresolved_document"}
	b := Reply{ID: sampleAccess().ID, Stop: a.Stop}
	for _, code := range []int{401, 403, 503} {
		if got := q.next(j, access, nil, []Reply{a}, code); len(got) != 1 || got[0].ID != a.ID || len(q.waiting) != 0 {
			t.Fatal("lost authentication or transport error")
		}
	}
	for _, r := range []Reply{a, b, a} {
		if len(q.next(j, access, nil, []Reply{r}, 409)) != 0 {
			t.Fatal("ordinary poll denied")
		}
	}
	normal := []Reply{{ID: a.ID, Error: "invalid_response"}}
	if len(q.waiting) != 2 || len(q.next(j, access, nil, normal, 422)) != 1 || len(q.next(j, access, nil, []Reply{}, 403)) != 0 {
		t.Fatal("treated an error as an ACK")
	}
	for _, id := range []string{b.ID, a.ID} {
		if got := q.next(j, access, nil, []Reply{}, 200); len(got) != 1 || got[0].ID != id {
			t.Fatal("wrong deferred stop")
		}
	}
	if len(q.waiting) != 0 {
		t.Fatal("duplicate stops")
	}
}
