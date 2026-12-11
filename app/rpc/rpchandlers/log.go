package rpchandlers

import (
	"github.com/QuantumDAG/QDAG/v2/infrastructure/logger"
	"github.com/QuantumDAG/QDAG/v2/util/panics"
)

var (
	log   = logger.RegisterSubSystem("RPCS")
	spawn = panics.GoroutineWrapperFunc(log)
)
