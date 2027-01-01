package agent

import (
	"strings"
	"time"
)

// The ATOL non-fiscal API confirms each call directly. CheckDocumentClosed
// is for fiscal documents. Neither an empty JSON object nor an idle device
// alone can confirm the print. Never retry a line or fall back to ProcessJson.
type nonFiscalPrinter interface {
	BeginNonfiscalDocument() error
	PrintTestLine(string) error
	EndNonfiscalDocument() error
	receiptClosed() bool
}

func printNonFiscal(d nonFiscalPrinter, task object, expires time.Time) (object, int) {
	items, _ := task["items"].([]any)
	if task["type"] != "nonFiscal" || len(items) == 0 {
		return nil, -1
	}
	lines := make([]string, len(items))
	for i, item := range items {
		fields, _ := item.(object)
		text, ok := fields["text"].(string)
		if !ok || fields["type"] != "text" || fields["alignment"] != "center" || strings.ContainsRune(text, 0) {
			return nil, -1
		}
		lines[i] = text
	}
	if !expires.After(time.Now()) || d.BeginNonfiscalDocument() != nil {
		return nil, -1
	}
	for _, text := range lines {
		if d.PrintTestLine(text) != nil {
			return nil, -1
		}
	}
	if d.EndNonfiscalDocument() != nil || !d.receiptClosed() {
		return nil, -1
	}
	return object{"status": "ready"}, 0
}
