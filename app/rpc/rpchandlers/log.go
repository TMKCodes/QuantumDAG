package rpchandlers

import (
	"github.com/QuantumDAG/QDAG/infrastructure/logger"
	"github.com/QuantumDAG/QDAG/util/panics"
)

var (
	log   = logger.RegisterSubSystem("RPCS")
	spawn = panics.GoroutineWrapperFunc(log)
)
