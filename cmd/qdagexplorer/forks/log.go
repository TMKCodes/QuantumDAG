package forks

import (
	"github.com/QuantumDAG/QDAG/infrastructure/logger"
	"github.com/QuantumDAG/QDAG/util/panics"
)

var (
	log   = logger.RegisterSubSystem("FORK")
	spawn = panics.GoroutineWrapperFunc(log)
)
