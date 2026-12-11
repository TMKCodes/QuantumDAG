package connmanager

import (
	"github.com/QuantumDAG/GDAG/v2/infrastructure/logger"
	"github.com/QuantumDAG/GDAG/v2/util/panics"
)

var (
	log   = logger.RegisterSubSystem("CMGR")
	spawn = panics.GoroutineWrapperFunc(log)
)
