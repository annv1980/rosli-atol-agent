package relay

import (
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"reflect"
	"regexp"
	"strings"
)

const benchDevice = "inflower"

var fnPattern = regexp.MustCompile("^[0-9]{16}$")
var trainingKinds = [...]string{"openShift", "sell", "sellReturn", "closeShift"}

func isTrainingReceipt(index int) bool { return index == 1 || index == 2 }

// Return the approved document. Never forward the original JSON to another
// parser that could interpret duplicate keys differently.
func trainingDocument(cmd command, index int, marker string) object {
	if index < 0 || index >= len(trainingKinds) || cmd.Device != benchDevice || cmd.Action != "submit" ||
		cmd.Guard != nil || cmd.Expires != nil || cmd.Serial != "" || cmd.Request == nil || cmd.ID != cmd.Request.UUID ||
		!uuidPattern.MatchString(cmd.ID) || len(cmd.Request.Tasks) != 1 {
		return nil
	}
	var received object
	if json.Unmarshal(cmd.Request.Tasks[0], &received) != nil {
		return nil
	}
	expected := object{"type": trainingKinds[index], "operator": object{"name": "Тест Росли"}, "electronically": false}
	if isTrainingReceipt(index) {
		expected["ignoreNonFiscalPrintErrors"] = false
		expected["taxationType"] = "usnIncome"
		expected["items"] = []any{object{"type": "position", "name": "ТЕСТ Росли" + marker, "quantity": float64(1), "price": float64(1), "amount": float64(1), "tax": object{"type": "none"}, "paymentMethod": "fullPayment", "paymentObject": "commodity"}}
		expected["payments"] = []any{object{"type": "cash", "sum": float64(1)}}
		expected["total"] = float64(1)
	}
	if !reflect.DeepEqual(received, expected) {
		return nil
	}
	return expected
}

func emulatorMatches(info object, tag string) bool {
	serial, _ := info["serial"].(string)
	execution, _ := info["execution"].(string)
	version, _ := info["version"].(string)
	return fnPattern.MatchString(serial) && fmt.Sprintf("%x", sha256.Sum256([]byte("verification/20261225/"+serial))) == tag &&
		strings.TrimSpace(execution) == "Эмулятор ФН с поддержкой ФФД 1.2" && strings.TrimSpace(version) == "fn 2.06/999"
}

func offlineTraining(reg object) bool {
	device, _ := reg["device"].(object)
	org, _ := reg["organization"].(object)
	tax, _ := org["taxationTypes"].([]any)
	inn, _ := org["vatin"].(string)
	return device["offlineMode"] == true && len(tax) == 1 && tax[0] == "usnIncome" && strings.TrimSpace(inn) == "9900000000"
}

func nonnegativeInteger(value any) bool {
	n, ok := value.(float64)
	return ok && n >= 0 && float64(int(n)) == n
}
