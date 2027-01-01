//go:build windows || atol_sdk_test

package agent

import (
	"fmt"
	"testing"
	"testing/synctest"
	"time"

	fptr "atol.ru/drivers10/fptr"
)

func TestFiscalStatePairedSale(t *testing.T) {
	for version, name := range map[uint]string{105: "1.05", 120: "1.2"} {
		for failure := 0; failure <= 7; failure++ {
			t.Run(fmt.Sprintf("%s/fail_%d", name, failure), func(t *testing.T) {
				synctest.Test(t, func(t *testing.T) {
					a, state, doc := sessionCommands(t, "sell")
					first, second := stateSteps(1), stateSteps(1)
					first[1].fields[fptr.LIBFPTR_PARAM_DEVICE_FFD_VERSION] = version
					first[1].fields[fptr.LIBFPTR_PARAM_FN_FFD_VERSION] = version
					first[5].fields[1209], second[5].fields[1209] = version, version
					sdk := &stateSDK{t: t, steps: expectedSessionReads("sell", first, second)}
					if failure != 0 {
						sdk.failure = len(first) + failure
					}
					j := Journal{t.TempDir()}
					d := &stateRegister{&sessionRegister{kind: "sell"}, sdk}
					invoke := testDriverPipe(t, j, func() printingDevice { return d })
					start := time.Now()
					runSession(t, a, j, invoke,
						exchangeTurn{issue: &state, advance: func() { time.Sleep(100 * time.Millisecond) }},
						exchangeTurn{issue: &doc, receive: func(r Reply) {
							if sdk.count != 8 || r.ID != state.ID || r.Error != "" ||
								r.Data["deviceInfo"].(object)["ffdVersion"] != name || r.Data["fnInfo"].(object)["fnFfdVersion"] != name {
								t.Fatal("incomplete server snapshot")
							}
						}},
						exchangeTurn{receive: func(r Reply) {
							if failure != 0 {
								if r.Error == "" || d.base.writes != 0 || sdk.count != sdk.failure {
									t.Fatalf("read failed at %d, writes=%d, queries=%d", sdk.failure, d.base.writes, sdk.count)
								}
								return
							}
							if r.Data["uuid"] != doc.ID || d.base.writes != 1 || sdk.count != 15 || d.reads != 0 {
								t.Fatal("unexpected sale or extra device query")
							}
							if d.called.Sub(start) != 100*time.Millisecond {
								t.Fatal("delay after the waiting response")
							}
						}},
					)
				})
			})
		}
	}
}
