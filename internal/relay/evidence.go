package relay

import "errors"

type object = map[string]any

// Never forward a provider message or an arbitrary subtree.
func fields(src object, keys ...string) object {
	out := object{}
	for _, key := range keys {
		v, present := src[key]
		if !present {
			continue
		}
		switch value := v.(type) {
		case nil, bool, float64:
			out[key] = v
		case string:
			if len(value) <= 2048 {
				out[key] = value
			}
		}
	}
	return out
}

func queryFields(field string, src object) object {
	switch field {
	case "deviceInfo":
		return fields(src, "serial", "modelName", "ffdVersion", "firmwareVersion")
	case "deviceStatus":
		return fields(src, "fnFiscal", "fnPresent", "paperPresent")
	case "fnStatus":
		return fields(src, "fiscalDocumentNumber")
	case "shiftStatus":
		return fields(src, "state", "number")
	case "fnInfo":
		info := fields(src, "serial", "ffdVersion")
		if warnings, ok := src["warnings"].(object); ok {
			info["warnings"] = fields(warnings, "memoryOverflow")
		}
		return info
	}
	return nil
}

func registrationFields(src object) (object, error) {
	device, ok := src["device"].(object)
	org, hasOrg := src["organization"].(object)
	if !ok || !hasOrg {
		return nil, errors.New("invalid response")
	}
	organization := fields(org, "vatin", "paymentsAddress")
	if taxes, ok := org["taxationTypes"].([]any); ok && len(taxes) <= 5 {
		for _, tax := range taxes {
			switch tax {
			case "osn", "usnIncome", "usnIncomeOutcome", "esn", "patent":
			default:
				return nil, errors.New("invalid response")
			}
		}
		organization["taxationTypes"] = taxes
	}
	return object{"organization": organization, "device": fields(device, "offlineMode", "registrationNumber", "ffdVersion", "paymentsPlace")}, nil
}

func fiscalTask(src object) (object, error) {
	out := object{"status": src["status"]}
	if src["error"] != nil {
		err, _ := src["error"].(object)
		code, ok := err["code"].(float64)
		if !ok || code < 0 || code > 65535 || float64(int(code)) != code {
			return nil, errors.New("invalid response")
		}
		out["error"] = object{"code": code}
	}
	value, present := src["result"]
	if !present {
		return out, nil
	}
	// Explicit null and a missing result have different meanings for ATOL 16/144.
	if value == nil {
		out["result"] = nil
		return out, nil
	}
	result, ok := value.(object)
	if !ok {
		return nil, errors.New("invalid response")
	}
	if _, tlv := result["documentTLV"]; tlv {
		return nil, errors.New("invalid response")
	}
	safe := object{}
	if result["fiscalParams"] != nil {
		params, ok := result["fiscalParams"].(object)
		if !ok {
			return nil, errors.New("invalid response")
		}
		safe["fiscalParams"] = fields(params, "fnNumber", "registrationNumber", "fiscalDocumentNumber", "fiscalDocumentSign",
			"shiftNumber", "fiscalReceiptNumber", "fiscalDocumentDateTime", "total")
		if _, ok := params["registrationNumber"]; ok && safe["fiscalParams"].(object)["registrationNumber"] == nil {
			return nil, errors.New("invalid response")
		}
	}
	if result["warnings"] != nil {
		warnings, ok := result["warnings"].(object)
		if !ok {
			return nil, errors.New("invalid response")
		}
		flags := object{}
		for _, key := range []string{"nonFiscal", "notPrinted", "recovered"} {
			if raw, exists := warnings[key]; exists {
				b, ok := raw.(bool)
				if !ok {
					return nil, errors.New("invalid response")
				}
				flags[key] = b
			}
		}
		safe["warnings"] = flags
	}
	out["result"] = safe
	return out, nil
}
