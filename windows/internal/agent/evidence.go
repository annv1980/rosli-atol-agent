package agent

// Keep the fields read by AtolDeviceFacts, AtolDiagnosticProtocol and
// AtolFiscalEvidence. Never forward a provider message or an arbitrary subtree.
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
		// Missing or malformed sensor readings are unknown, never false.
		status := object{}
		for _, key := range []string{"fnFiscal", "fnPresent", "paperPresent", "coverOpened", "blocked"} {
			if value, ok := src[key].(bool); ok {
				status[key] = value
			}
		}
		return status
	case "fnStatus":
		return fields(src, "fiscalDocumentNumber")
	case "shiftStatus":
		return fields(src, "state", "number")
	case "fnInfo":
		// In getFnInfo, ffdVersion is the KKT version again. Only
		// fnFfdVersion is read from LIBFPTR_PARAM_FN_FFD_VERSION.
		info := fields(src, "serial")
		switch src["fnFfdVersion"] {
		case "1.0", "1.05", "1.1", "1.2":
			info["fnFfdVersion"] = src["fnFfdVersion"]
		}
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
		return nil, errResponse
	}
	organization := fields(org, "vatin")
	if taxes, ok := org["taxationTypes"].([]any); ok && len(taxes) <= 5 {
		for _, tax := range taxes {
			switch tax {
			case "osn", "usnIncome", "usnIncomeOutcome", "esn", "patent":
			default:
				return nil, errResponse
			}
		}
		organization["taxationTypes"] = taxes
	}
	return object{"organization": organization, "device": fields(device, "offlineMode", "registrationNumber", "ffdVersion")}, nil
}

func completedTask(result object) (object, error) {
	if result == nil {
		return nil, errResponse
	}
	if _, tlv := result["documentTLV"]; tlv {
		return nil, errResponse
	}
	safe := object{}
	if result["fiscalParams"] != nil {
		params, ok := result["fiscalParams"].(object)
		if !ok {
			return nil, errResponse
		}
		safe["fiscalParams"] = fields(params, "fnNumber", "registrationNumber", "fiscalDocumentNumber", "fiscalDocumentSign",
			"shiftNumber", "fiscalReceiptNumber", "fiscalDocumentDateTime", "total")
		if _, ok := params["registrationNumber"]; ok && safe["fiscalParams"].(object)["registrationNumber"] == nil {
			return nil, errResponse
		}
	}
	if result["warnings"] != nil {
		warnings, ok := result["warnings"].(object)
		if !ok {
			return nil, errResponse
		}
		flags := object{}
		for _, key := range []string{"nonFiscal", "notPrinted", "recovered"} {
			if raw, exists := warnings[key]; exists {
				b, ok := raw.(bool)
				if !ok {
					return nil, errResponse
				}
				flags[key] = b
			}
		}
		safe["warnings"] = flags
	}
	return object{"status": "ready", "result": safe}, nil
}
