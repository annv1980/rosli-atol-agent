package agent

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"path/filepath"
	"time"
)

// Only the installer consumes the one-use grant. A normal start, replacement,
// or reconnection response cannot grant a forced restart.
type RestartGrant struct {
	Package, Receipt string
}

func (c Cloud) AllowRestart(ctx context.Context, id, secret string, a Access) (RestartGrant, bool) {
	if !a.Valid() {
		return RestartGrant{}, false
	}
	var result struct {
		Package string          `json:"package_sha256"`
		Receipt json.RawMessage `json:"restart_receipt_id"`
		Public  string          `json:"public_id"`
		Serial  string          `json:"service_serial"`
		Allowed bool            `json:"restart_idle_allowed"`
	}
	status := c.postAccess(ctx, id, secret, object{
		"service_action": "restart_idle", "complete": true,
		"serial_number": a.Serial, "service_key_hash": fmt.Sprintf("%x", sha256.Sum256([]byte(a.Token))),
	}, &result)
	if status != 200 || ctx.Err() != nil || !result.Allowed || result.Public != a.Public || result.Serial != a.Serial || !key.MatchString(result.Package) {
		return RestartGrant{}, false
	}
	// Only explicit null confirms there is no disputed original.
	grant := RestartGrant{Package: result.Package}
	if string(result.Receipt) != "null" && (json.Unmarshal(result.Receipt, &grant.Receipt) != nil || !uuid.MatchString(grant.Receipt)) {
		return RestartGrant{}, false
	}
	return grant, true
}

// A fresh probe does not lease work. The USB child checks both the serial
// and the closed document state for identify. Never submit, print or bind.
func (c Cloud) CheckRestart(ctx context.Context, a Access, j Journal, id, receipt string, invoke DeviceCall) (connected, verified bool) {
	if !a.Valid() || !uuid.MatchString(id) || receipt != "" && !uuid.MatchString(receipt) {
		return false, false
	}
	limit, cancel := context.WithTimeout(ctx, 90*time.Second)
	defer cancel()
	if !c.Bound(limit, a) || limit.Err() != nil {
		return false, false
	}
	r := invoke(limit, a.Serial, Command{Action: "identify", ID: id, Device: a.Device})
	info, _ := r.Data["deviceInfo"].(object)
	if limit.Err() != nil || r.ID != id || r.Error != "" || r.Stop != "" || info["serial"] != a.Serial {
		return false, false
	}
	if receipt == "" {
		return true, true
	}
	// Only the existing service may request a read of the original evidence.
	// Recovery never receives a sales payload from setup.
	i, ok := readIntent(filepath.Join(j.Dir, receipt), a.Public+"/"+a.Serial+"/"+a.Device, receipt)
	if !ok || !key.MatchString(i.Receipt) {
		return true, false
	}
	proof := j.recoverMissing(limit, a, Command{Action: "result", ID: receipt, Device: a.Device}, invoke, i.unresolved())
	return limit.Err() == nil, limit.Err() == nil && verifiedRecovery(proof, a.Serial, i)
}
