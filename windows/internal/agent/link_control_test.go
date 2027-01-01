package agent

import (
	"context"
	"net/http"
	"strings"
	"testing"
	"testing/synctest"
	"time"
)

func TestOnlyKnownEmptyRequestsEnableLinkRecovery(t *testing.T) {
	const base = `{"token":"test","service_serial":"1",`
	for extra, want := range map[string]pollStage{
		`"results":[],"service_probe":false,"service_request_id":"abc","service_single_session":true,"service_wait":true}`: idlePoll,
		`"results":[],"service_probe":true,"service_wait":true}`:                                                           uncontrolled,
		`"results":[],"service_probe":false,"service_single_session":true,"service_wait":true}`:                            uncontrolled,
		`"results":[],"service_probe":false,"service_request_id":"abc","service_wait":true}`:                               uncontrolled,
		`"results":[],"service_probe":false,"service_copy_check":true,"service_request_id":"abc"}`:                         idlePoll,
		`"results":[],"service_probe":true,"service_copy_check":true}`:                                                     uncontrolled,
		`"results":[],"service_probe":false,"service_copy_check":false}`:                                                   uncontrolled,
		`"results":[],"service_probe":false,"service_copy_check":true,"service_receipt_id":"abc"}`:                         uncontrolled,
		`"results":[{"id":"abc"}],"service_probe":false,"service_copy_check":true}`:                                        uncontrolled,
		`"results":[],"service_probe":true}`:                                                                               bindingProbe,
		`"results":[],"service_probe":false}`:                                                                              idlePoll,
		`"results":[],"service_probe":false,"service_request_id":"abc"}`:                                                   idlePoll,
		`"results":[],"service_probe":true,"service_request_id":"abc"}`:                                                    uncontrolled,
		`"results":[],"service_probe":false,"service_receipt_id":"abc"}`:                                                   uncontrolled,
		`"results":[{"id":"abc"}],"service_probe":false}`:                                                                  uncontrolled,
		`"results":[{"id":"abc"}],"service_probe":true}`:                                                                   uncontrolled,
		`"results":null,"service_probe":true}`:                                                                             uncontrolled,
		`"results":[],"service_probe":false}{}`:                                                                            uncontrolled,
		`"results":[]}`:                                                                                                    uncontrolled,
	} {
		r, err := http.NewRequest(http.MethodPost, api, strings.NewReader(base+extra))
		if err != nil || pollKind(r) != want {
			t.Errorf("wrong control path for %s", extra)
		}
	}
}

func TestNewHelperCanReplaceOnlyAnExpiredLinkRequest(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		controls := NewServiceControls()
		calls := 0
		stale := func(func()) { t.Error("wrong request") }
		apply := func(func()) { calls++ }
		controls.QueueLink(apply)
		controls.QueueLink(stale)
		(<-controls.link).run(t.Context(), nil)
		controls.QueueLink(stale)
		time.Sleep(IdleResponseWindow)
		controls.QueueLink(apply)
		(<-controls.link).run(t.Context(), nil)
		controls.QueueLink(stale)
		time.Sleep(IdleResponseWindow)
		(<-controls.link).run(t.Context(), nil)
		ctx, cancel := context.WithCancel(t.Context())
		cancel()
		controls.QueueLink(stale)
		(<-controls.link).run(ctx, nil)
		if calls != 2 || len(controls.link) != 0 {
			t.Fatal(calls)
		}
	})
}
