package connmanager

import (
	"testing"
	"time"
)

func TestShouldWarnAboutNoPeers(t *testing.T) {
	connectionManager := &ConnectionManager{}
	start := time.Now()
	for _, step := range []struct {
		after       time.Duration
		connections int
		want        bool
	}{
		{0, 0, false},
		{30 * time.Second, 0, false},
		{time.Minute, 0, true},
		{2 * time.Minute, 0, false},
		{11 * time.Minute, 0, true},
		{12 * time.Minute, 1, false},
		{22 * time.Minute, 0, false}, // the last peer has just left
		{23 * time.Minute, 0, true},
	} {
		if got := connectionManager.shouldWarnAboutNoPeers(start.Add(step.after), step.connections); got != step.want {
			t.Errorf("after %s with %d connections: got %t, want %t", step.after, step.connections, got, step.want)
		}
	}
}
