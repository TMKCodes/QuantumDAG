package grpcclient

import (
	"github.com/QuantumDAG/GDAG/v2/infrastructure/logger"
	"github.com/QuantumDAG/GDAG/v2/util/panics"
)

var (
	log   = logger.RegisterSubSystem("RPCC")
	spawn = panics.GoroutineWrapperFunc(log)
)
