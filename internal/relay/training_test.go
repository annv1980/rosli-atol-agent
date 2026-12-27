package relay

import (
	"encoding/json"
	"fmt"
	"strings"
	"testing"
)

const id = "00000000-0000-4000-8000-000000000011"
const sampleFN = "1111222233334444"
const trainingReceipt = `{"type":"sell","operator":{"name":"Тест Росли"},"electronically":false,"ignoreNonFiscalPrintErrors":false,"taxationType":"usnIncome","items":[{"type":"position","name":"ТЕСТ Росли","quantity":1,"price":1,"amount":1,"tax":{"type":"none"},"paymentMethod":"fullPayment","paymentObject":"commodity"}],"payments":[{"type":"cash","sum":1}],"total":1}`

func trialCommand(index int) command {
	text := `{"type":"` + trainingKinds[index] + `","operator":{"name":"Тест Росли"},"electronically":false}`
	if index == 1 || index == 2 {
		text = strings.Replace(trainingReceipt, "sell", trainingKinds[index], 1)
	}
	uid := fmt.Sprintf("00000000-0000-4000-8000-%012d", index+1)
	return command{ID: uid, Device: benchDevice, Action: "submit", Request: &taskRequest{UUID: uid, Tasks: []json.RawMessage{json.RawMessage(text)}}}
}

func TestTrainingTaskScope(t *testing.T) {
	for i := range trainingKinds {
		if trainingDocument(trialCommand(i), i, "") == nil {
			t.Fatal("missing approved task")
		}
		if trainingDocument(trialCommand(i), (i+1)%4, "") != nil {
			t.Fatal("wrong order")
		}
	}
	for _, replacement := range [][2]string{{`"total":1`, `"total":2`}, {"cash", "electronically"}, {"sell", "sellReturn"}, {"ТЕСТ Росли", "Роза"}, {"commodity", "service"}, {`"type":"sell"`, `"type":"sell","extra":true`}} {
		cmd := trialCommand(1)
		cmd.Request.Tasks[0] = json.RawMessage(strings.Replace(trainingReceipt, replacement[0], replacement[1], 1))
		if trainingDocument(cmd, 1, "") != nil {
			t.Fatal(replacement)
		}
	}
	cmd := trialCommand(1)
	cmd.Request.UUID = id
	if trainingDocument(cmd, 1, "") != nil {
		t.Fatal("wrong task")
	}
}
