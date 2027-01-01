package agent

import (
	"context"
	"net/http"
)

// Only a fresh journal intent can reach this call. Replaying a locally
// stored answer or reading the original FN document needs no claim.
func (c Cloud) receiptCall(a Access, requestID string, invoke DeviceCall, status *int) DeviceCall {
	return func(ctx context.Context, serial string, job Command) Reply {
		receipt := job.check != nil && job.check.Receipt != ""
		// validDocument reserves this guard exclusively for a numbered copy.
		numbered := job.Guard != nil && job.Guard.CopyDigest != ""
		if job.Action != "submit" || (!receipt && !numbered) {
			return invoke(ctx, serial, job)
		}
		code := c.claimReceipt(ctx, a, job.ID, requestID)
		if code == http.StatusUnauthorized || code == http.StatusForbidden {
			*status = code
		}
		if code != http.StatusOK || ctx.Err() != nil {
			return unknown(job.ID)
		}
		return invoke(ctx, serial, job)
	}
}

// No customer data leaves the local journal. A legacy server sees only a
// probe and cannot confirm the receipt. Lost confirmation never permits USB.
func (c Cloud) claimReceipt(ctx context.Context, a Access, id, requestID string) int {
	return c.claim(ctx, a, id, requestID, "")
}

func (c Cloud) claim(ctx context.Context, a Access, id, requestID, digest string) int {
	if (c.model() != nil) != (digest != "") {
		return 0
	}
	var ack struct {
		Model    string    `json:"model_digest,omitempty"`
		Serial   string    `json:"service_serial"`
		Receipt  string    `json:"service_receipt_id"`
		Request  string    `json:"service_request_id"`
		Commands []Command `json:"commands"`
	}
	body := object{
		"results": []Reply{}, "service_probe": true,
		"service_request_id": requestID, "service_receipt_id": id,
	}
	if digest != "" {
		body["service_model"] = true
	}
	status := c.postExchange(ctx, a, body, &ack)
	if status == http.StatusOK && (ack.Model != digest || ack.Serial != a.Serial || ack.Receipt != id || ack.Request != requestID || ack.Commands == nil || len(ack.Commands) != 0) {
		return 0
	}
	return status
}
