package blockrelay

import (
	"testing"
	"testing/synctest"
	"time"

	"github.com/QuantumDAG/QDAG/v2/app/appmessage"
	"github.com/QuantumDAG/QDAG/v2/app/protocol/flowcontext"
	"github.com/QuantumDAG/QDAG/v2/infrastructure/config"
	"github.com/QuantumDAG/QDAG/v2/infrastructure/network/netadapter/router"
	"github.com/pkg/errors"
)

type ibdTimeoutContext struct {
	*flowcontext.FlowContext
	config *config.Config
}

func (c *ibdTimeoutContext) Config() *config.Config { return c.config }

func newIBDTimeoutFlow(disabled bool) *handleIBDFlow {
	return &handleIBDFlow{IBDContext: &ibdTimeoutContext{config: &config.Config{Flags: &config.Flags{
		DisableIBDTimeout:      disabled,
		NearlySyncedIBDTimeout: 10 * time.Minute,
		IBDTimeout:             8 * time.Hour,
	}}}}
}

// TestIBDTimeout pins that a nearly synced node gives up on an IBD that stalls and not on one that takes long. The
// ten minutes used to limit the whole IBD, so a node that needed longer was cut off and started over forever.
func TestIBDTimeout(t *testing.T) {
	const never = 1000 * time.Hour
	for _, test := range []struct {
		name           string
		disabled       bool
		isNearlySynced bool
		progressUntil  time.Duration // progress is made every minute until then
		finishAfter    time.Duration
		wantTimeoutAt  time.Duration // zero when the IBD has to finish
	}{
		{"nearly synced, long but moving", false, true, time.Hour, time.Hour + time.Second, 0},
		{"nearly synced, stalls at once", false, true, 0, never, 10 * time.Minute},
		{"nearly synced, stalls later", false, true, 30 * time.Minute, never, 40 * time.Minute},
		{"nearly synced, moving without end", false, true, 9 * time.Hour, never, 8 * time.Hour},
		{"far behind, silent for an hour", false, false, 0, time.Hour, 0},
		{"far behind, never ends", false, false, 0, never, 8 * time.Hour},
		{"timeout disabled", true, true, 0, 100 * time.Hour, 0},
	} {
		t.Run(test.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				flow := newIBDTimeoutFlow(test.disabled)
				start := time.Now()
				flow.markProgress()
				go func() {
					for time.Since(start) < test.progressUntil {
						time.Sleep(time.Minute)
						flow.markProgress()
					}
				}()
				ibdDone := make(chan error, 1)
				errIBD := errors.New("the result of the IBD")
				time.AfterFunc(test.finishAfter, func() { ibdDone <- errIBD })

				stall, total := flow.ibdTimeouts(test.isNearlySynced)
				err, reason := flow.waitForIBD(ibdDone, stall, total)
				elapsed := time.Since(start)
				if test.wantTimeoutAt == 0 {
					if reason != "" || !errors.Is(err, errIBD) {
						t.Fatalf("after %s: got error %v and timeout %q, want the result of the IBD", elapsed, err, reason)
					}
				} else if reason == "" || elapsed != test.wantTimeoutAt {
					t.Fatalf("got timeout %q after %s, want one after %s", reason, elapsed, test.wantTimeoutAt)
				}
				time.Sleep(10 * time.Hour) // let the progress goroutine end
			})
		})
	}
}

// TestStoppedIBDProcessesNoHeader pins that an IBD that timed out leaves the headers it already received alone. It went
// on inserting them while the next IBD could already be running.
func TestStoppedIBDProcessesNoHeader(t *testing.T) {
	flow := newIBDTimeoutFlow(false)
	flow.stopped.Store(true)
	// A nil consensus panics when it is used
	err := flow.processHeader(nil, &appmessage.MsgBlockHeader{})
	if !errors.Is(err, router.ErrRouteClosed) {
		t.Fatalf("got %v, want the error of a closed connection", err)
	}
}
