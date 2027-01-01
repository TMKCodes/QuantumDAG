package pruningproofmanager

import (
	"github.com/QuantumDAG/QDAG/infrastructure/logger"
	"github.com/QuantumDAG/QDAG/util/panics"
)

var (
	log   = logger.RegisterSubSystem("PPMN")
	spawn = panics.GoroutineWrapperFunc(log)
)
