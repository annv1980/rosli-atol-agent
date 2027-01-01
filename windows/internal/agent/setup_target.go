package agent

import (
	"context"
	"crypto/sha256"
	"fmt"
	"time"
)

// SetupTarget is specific to the interactive installer. Older service
// clients reject these extra fields, so they cannot activate an update.
type SetupTarget struct {
	Target
	PreviousPrints  *[]string      `json:"previous_prints,omitempty"`
	Detect          bool           `json:"detect_serial,omitempty"`
	Automatic       bool           `json:"automatic,omitempty"`
	Installed       bool           `json:"installed,omitempty"`
	ReceiptContract string         `json:"receipt_contract,omitempty"`
	ChangeVersion   bool           `json:"change_version,omitempty"`
	PackageDigest   string         `json:"package_sha256,omitempty"`
	WorkPending     *bool          `json:"work_pending,omitempty"`
	Preview         *PreviewUpdate `json:"preview_update,omitempty"`
}

type PreviewUpdate struct {
	Package string   `json:"package_sha256"`
	Prints  []string `json:"print_digests"`
}

func (c Cloud) ReadSetup(ctx context.Context, id, secret string) (SetupTarget, bool) {
	return c.setupRequest(ctx, id, secret, object{"setup_info": true})
}

// Only a digest of a locally enrolled service can select an existing binding.
// The stored service token never travels in the installer request.
func (c Cloud) IdentifySetup(ctx context.Context, id, secret, number string, matched, previous Access) (SetupTarget, bool) {
	if !serial.MatchString(number) {
		return SetupTarget{}, false
	}
	request := object{"service_action": "identify", "complete": true, "serial_number": number}
	if matched.Valid() && matched.Serial == number {
		request["service_key_hash"] = fmt.Sprintf("%x", sha256.Sum256([]byte(matched.Token)))
	}
	if previous.Valid() && previous.Serial != number {
		request["previous_serial"] = previous.Serial
		request["previous_key_hash"] = fmt.Sprintf("%x", sha256.Sum256([]byte(previous.Token)))
	}
	target, ok := c.setupRequest(ctx, id, secret, request)
	return target, ok && target.Detect && target.Serial == number
}

func (c Cloud) setupRequest(ctx context.Context, id, secret string, request object) (SetupTarget, bool) {
	var target SetupTarget
	status := c.postAccess(ctx, id, secret, request, &target)
	if status != 200 || !uuid.MatchString(target.Public) || !device.MatchString(target.Device) ||
		(target.Restore || target.Serial != "") && !serial.MatchString(target.Serial) {
		return SetupTarget{}, false
	}
	if target.Detect && !target.Automatic || target.Automatic && target.Restore || target.Installed && (!target.Automatic || target.Serial == "") {
		return SetupTarget{}, false
	}
	if target.Preview != nil && (!target.Installed || !key.MatchString(target.Preview.Package) || target.Preview.Prints == nil) {
		return SetupTarget{}, false
	}
	if target.ChangeVersion {
		return target, target.Restore && key.MatchString(target.PackageDigest) && target.WorkPending != nil && target.ReceiptContract != ""
	}
	return target, target.PackageDigest == "" && target.WorkPending == nil && target.ReceiptContract == ""
}

func (c Cloud) AllowReplacement(ctx context.Context, id, secret string, current Access) bool {
	return c.allowService(ctx, id, secret, current, "replace")
}

// The installer has no work queue. Only a response for this grant, key and
// serial can confirm that the register is visible to POS.
func (c Cloud) CheckPOS(ctx context.Context, a Access, resume bool) (ready, failed bool, remaining time.Duration) {
	if !a.Valid() {
		return false, true, 0
	}
	action := "check_pos"
	if resume {
		action = "resume_pos"
	}
	var result struct {
		Wait      *int `json:"wait_seconds"`
		Completed bool
		Failed    bool
		Public    string `json:"public_id"`
		Serial    string `json:"service_serial"`
	}
	status := c.postAccess(ctx, a.ID, a.Secret, object{
		"serial_number": a.Serial,
		"complete":      true, "service_action": action,
		"service_key_hash": fmt.Sprintf("%x", sha256.Sum256([]byte(a.Token))),
	}, &result)
	if status != 200 {
		return false, status == 401 || status == 403 || status == 409 || status == 410 || status == 422, 0
	}
	if result.Public != a.Public || result.Serial != a.Serial || result.Failed {
		return false, true, 0
	}
	if !result.Completed && result.Wait != nil {
		if *result.Wait <= 0 || *result.Wait > 3600 {
			return false, true, 0
		}
		remaining = time.Duration(*result.Wait) * time.Second
	}
	return result.Completed, false, remaining
}
