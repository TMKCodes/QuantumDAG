package pruningmanager

import (
	"github.com/QuantumDAG/QDAG/v2/domain/consensus/model"
	"github.com/QuantumDAG/QDAG/v2/infrastructure/logger"
	"sync"
	"time"
)

func ConfigurePruningDiagnostics(manager model.PruningManager, enabled bool) {
	manager.(*pruningManager).pruningDiagnostics = enabled
}

type diagnosticLocker struct {
	sync.Locker
	owner string
	start time.Time
	wait  time.Duration
	onEnd func()
}

func (pm *pruningManager) diagnosticLock(l sync.Locker, owner string) sync.Locker {
	if !pm.pruningDiagnostics {
		return l
	}
	return &diagnosticLocker{Locker: l, owner: owner}
}
func (l *diagnosticLocker) Lock() {
	a := time.Now()
	l.Locker.Lock()
	l.onEnd = logger.LogAndMeasureExecutionTime(log, "pruningManager.diagnosticLocker.Lock")
	l.start = time.Now()
	l.wait = l.start.Sub(a)
}
func (l *diagnosticLocker) Unlock() {
	elapsed := time.Since(l.start)
	onEnd := l.onEnd
	l.onEnd = nil
	l.Locker.Unlock()
	onEnd()
	log.Infof("Pruning diagnostics: owner=%s consensus_lock_wait=%s consensus_lock_hold=%s", l.owner, l.wait, elapsed)
}
