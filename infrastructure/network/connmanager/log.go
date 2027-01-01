package connmanager

import (
	"github.com/QuantumDAG/QDAG/infrastructure/logger"
	"github.com/QuantumDAG/QDAG/util/panics"
)

var (
	log   = logger.RegisterSubSystem("CMGR")
	spawn = panics.GoroutineWrapperFunc(log)
)
