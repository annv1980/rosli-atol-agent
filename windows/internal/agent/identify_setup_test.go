package agent

import (
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"net/http"
	"strings"
	"testing"
)

func TestIdentifySetupKeepsServiceTokensLocalAndVerifiesReturnedNumber(t *testing.T) {
	a, client := sampleAccess(), NewCloud()
	old := a
	old.Serial, old.Token = "000234", strings.Repeat("c", 64)
	reply := SetupTarget{Target: Target{Serial: a.Serial, Public: a.Public, Device: a.Device},
		Installed: true, Automatic: true, Detect: true, PreviousPrints: &[]string{}}
	calls := 0
	client.client.Transport = transport(func(r *http.Request) (*http.Response, error) {
		calls++
		var body object
		if r.URL.String() != api+"installations/"+a.ID+"/access" || json.NewDecoder(r.Body).Decode(&body) != nil ||
			len(body) != 8 || body["service_action"] != "identify" || body["secret"] != a.Secret ||
			body["service_version"] != Version || body["complete"] != true || body["serial_number"] != a.Serial ||
			body["previous_serial"] != old.Serial || body["service_key_hash"] != fmt.Sprintf("%x", sha256.Sum256([]byte(a.Token))) ||
			body["previous_key_hash"] != fmt.Sprintf("%x", sha256.Sum256([]byte(old.Token))) {
			t.Fatal("wrong identification data")
		}
		data, _ := json.Marshal(reply)
		return response(http.StatusOK, string(data))
	})
	selectUSB := func() (SetupTarget, bool) { return client.IdentifySetup(t.Context(), a.ID, a.Secret, a.Serial, a, old) }
	target, ok := selectUSB()
	if !ok || !target.Installed || target.PreviousPrints == nil || len(*target.PreviousPrints) != 0 {
		t.Fatal("lost switch proof")
	}
	reply.Serial = "123"
	if _, ok = selectUSB(); ok || calls != 2 {
		t.Fatal("serial mismatch")
	}
	reply.Serial, reply.Detect = a.Serial, false
	if _, ok = selectUSB(); ok {
		t.Fatal("ordinary grant accepted")
	}
	if _, ok = client.IdentifySetup(t.Context(), a.ID, a.Secret, "", a, old); ok || calls != 3 {
		t.Fatal("read failure made a request")
	}
}
