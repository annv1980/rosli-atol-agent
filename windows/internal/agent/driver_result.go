package agent

import "encoding/json"

func driverJSON(data string) (object, int) {
	var out object
	if len(data) > maxExchange || json.Unmarshal([]byte(data), &out) != nil || len(out) == 0 {
		return nil, -1
	}
	return out, 0
}
