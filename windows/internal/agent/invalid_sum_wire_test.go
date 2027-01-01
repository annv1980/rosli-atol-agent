package agent

import (
	"os"
	"testing"
)

func TestDirectError16WireMatchesServerFixture(t *testing.T) {
	raw, err := os.ReadFile("testdata/direct_error_16.json")
	if err != nil {
		t.Fatal(err)
	}
	var expected Reply
	c := sale(t)
	if decode(raw, &expected) != nil || !expected.invalidSum(c.ID) {
		t.Fatal("unexpected error envelope")
	}
	for _, registered := range []bool{false, true} {
		d := &invalidSumDevice{successiveSales: successiveSales{last: 9}, recorded: registered}
		got := perform(d, sampleAccess().Serial, c)
		if d.attempts != 1 || (d.last == 10) != registered || fingerprint(got) != fingerprint(expected) {
			t.Fatal("wire response mismatch for identical driver code")
		}
	}
}
