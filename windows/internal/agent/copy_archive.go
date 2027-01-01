package agent

import (
	"math"
	"strconv"
)

// Only a single, numbered SDK report can represent a receipt copy.
func copyNumber(task object) int {
	fd, ok := task["fiscalDocumentNumber"].(float64)
	if !ok || fd < 1 || float64(int(fd)) != fd || len(task) != 2 || task["type"] != "printFnDocument" {
		return 0
	}
	return int(fd)
}

// Read the requested receipt, not the current head of the FN. The driver's
// return code alone cannot establish which document it actually returned.
func copyArchive(d driver, before object, fd int, serial, device string) string {
	head, ok := before["fnStatus"].(object)["fiscalDocumentNumber"].(float64)
	if !ok || head != math.Trunc(head) || head < float64(fd) || fd < 1 || before["queueStatus"].(object)["isBlocked"] != false {
		return ""
	}
	raw, code := d.call(object{"type": "getFnDocument", "fiscalDocumentNumber": fd, "withRawData": false}, nil)
	tags, ok := raw["documentTLV"].(object)
	reg := before["registration"].(object)["device"].(object)
	if code != 0 || !ok || tags["short"] != false || tags["fiscalDocumentType"] != "receipt" ||
		tags["1040"] != float64(fd) || tags["1041"] != before["fnInfo"].(object)["serial"] ||
		tags["1037"] != reg["registrationNumber"] {
		return ""
	}
	full105 := tags["1209"] == float64(2) && reg["ffdVersion"] == "1.05" && before["deviceInfo"].(object)["ffdVersion"] == "1.05"
	digest := copyDigest(tags, full105)
	if digest == "" {
		return ""
	}
	after, reason := readDevice(d, serial, device, true)
	if reason != "" || fingerprint(before) != fingerprint(after) {
		return ""
	}
	return digest
}

// Same ordered, integer-only receipt representation as AtolFnVat::copyDigest.
// Neither item text nor raw TLV may be sent back or added to the journal.
func copyDigest(tags object, full105 bool) string {
	lines, _ := tags["1059"].([]any)
	sign, _ := tags["1077"].(string)
	value, err := strconv.ParseUint(sign, 16, 48)
	if len(lines) == 0 || len(sign) != 12 || err != nil || (tags["1054"] != float64(1) && tags["1054"] != float64(2)) {
		return ""
	}
	items := make([]any, 0, len(lines))
	for _, row := range lines {
		line, _ := row.(object)
		title, _ := line["1030"].(string)
		method, present := line["1214"]
		if !present && full105 {
			method = float64(4)
		}
		qty, price, amount := copyUnits(line["1023"], 1000), copyUnits(line["1079"], 100), copyUnits(line["1043"], 100)
		vat, how, subject := copyUnits(line["1199"], 1), copyUnits(method, 1), copyUnits(line["1212"], 1)
		if title == "" || qty <= 0 || price < 0 || amount < 0 || vat <= 0 || how <= 0 || subject <= 0 {
			return ""
		}
		items = append(items, []any{title, qty, price, amount, vat, how, subject})
	}
	shift, receipt, total := copyUnits(tags["1038"], 1), copyUnits(tags["1042"], 1), copyUnits(tags["1020"], 100)
	if shift <= 0 || receipt <= 0 || total <= 0 {
		return ""
	}
	return fingerprint([]any{tags["1041"], tags["1037"], tags["1040"], shift, receipt, uint32(value), tags["1054"], total, items})
}

func copyUnits(raw any, scale float64) int64 {
	v, ok := raw.(float64)
	if !ok || v < 0 || v*scale > 999999999999 {
		return -1
	}
	n := int64(math.Round(v * scale))
	if float64(n)/scale != v {
		return -1
	}
	return n
}
