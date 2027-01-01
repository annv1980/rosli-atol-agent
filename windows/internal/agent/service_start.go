package agent

import (
	"context"
	"crypto/sha256"
	"fmt"
)

// AllowStart consumes the short-lived setup grant for the existing installation.
// It never activates a connection, sends an exchange or requests a job.
func (c Cloud) AllowStart(ctx context.Context, id, secret string, current Access) bool {
	return c.allowService(ctx, id, secret, current, "")
}

func (c Cloud) AllowReconnect(ctx context.Context, id, secret string, current Access) bool {
	return c.allowService(ctx, id, secret, current, "reconnect")
}

func (c Cloud) allowService(ctx context.Context, id, secret string, current Access, action string) bool {
	if !current.Valid() {
		return false
	}
	var result struct {
		Allowed   bool   `json:"start_allowed"`
		Reconnect bool   `json:"reconnect_allowed"`
		Replace   bool   `json:"replace_allowed"`
		Public    string `json:"public_id"`
		Serial    string `json:"service_serial"`
	}
	body := object{
		"complete":      true,
		"serial_number": current.Serial, "service_key_hash": fmt.Sprintf("%x", sha256.Sum256([]byte(current.Token))),
	}
	if action != "" {
		body["service_action"] = action
	}
	code := c.postAccess(ctx, id, secret, body, &result)
	if code != 200 || result.Public != current.Public || result.Serial != current.Serial {
		return false
	}
	switch action {
	case "":
		return result.Allowed && !result.Reconnect && !result.Replace
	case "reconnect":
		return result.Reconnect && !result.Allowed && !result.Replace
	case "replace":
		return result.Replace && !result.Allowed && !result.Reconnect
	default:
		return false
	}
}
