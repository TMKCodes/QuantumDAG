package standalone

import (
	"github.com/QuantumDAG/QDAG/infrastructure/logger"
	"github.com/QuantumDAG/QDAG/util/panics"
)

var (
	log   = logger.RegisterSubSystem("NTAR")
	spawn = panics.GoroutineWrapperFunc(log)
)
