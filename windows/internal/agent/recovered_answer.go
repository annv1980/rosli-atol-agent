package agent

import "encoding/json"

// Read only the fiscal identity. Nothing from a document's positions or
// payments can be forwarded by this path or used as proof of paper output.
func receiptProof(r Reply, serial string, i intent, recovered bool) (proof, bool) {
	p, ok := interruptedProof(r, serial, i, recovered)
	if !ok {
		return proof{}, false
	}
	for _, kind := range []string{"sell", "sellReturn"} {
		p.Kind = kind
		if p.matches(i) {
			return p, true
		}
	}
	return proof{}, false
}

func interruptedProof(r Reply, serial string, i intent, recovered bool) (proof, bool) {
	var p proof
	if r.ID != i.ID || r.Data["uuid"] != i.ID || r.Error != "" || r.Stop != "" {
		return p, false
	}
	var tasks []struct {
		Status string
		Result struct {
			Warnings struct{ NotPrinted, Recovered, NonFiscal bool }
			Params   struct {
				FN           string  `json:"fnNumber"`
				Registration string  `json:"registrationNumber"`
				FD           int     `json:"fiscalDocumentNumber"`
				Shift        int     `json:"shiftNumber"`
				Receipt      int     `json:"fiscalReceiptNumber"`
				Total        float64 `json:"total"`
				Sign         string  `json:"fiscalDocumentSign"`
				Date         string  `json:"fiscalDocumentDateTime"`
			} `json:"fiscalParams"`
		} `json:"result"`
	}
	raw, err := json.Marshal(r.Data["results"])
	if err != nil || json.Unmarshal(raw, &tasks) != nil || len(tasks) != 1 || tasks[0].Status != "ready" {
		return p, false
	}
	flags := tasks[0].Result.Warnings
	if !flags.NotPrinted || flags.NonFiscal || flags.Recovered != recovered {
		return p, false
	}
	v := tasks[0].Result.Params
	p = proof{Position: position{serial, v.FN, v.Registration, v.Shift, v.FD}, Number: v.Receipt, Sign: v.Sign, Date: v.Date, Total: v.Total}
	return p, true
}

// A child response with the right UUID alone cannot become a durable answer.
func verifiedRecovery(r Reply, serial string, i intent) bool {
	p, ok := receiptProof(r, serial, i, true)
	expected := p.reply(i.ID)
	if r.JournalError == journalError {
		expected.JournalError = journalError
	}
	return ok && fingerprint(r) == fingerprint(expected)
}
