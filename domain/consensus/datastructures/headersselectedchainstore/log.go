package headersselectedchainstore

import (
	"github.com/QuantumDAG/QDAG/infrastructure/logger"
	"github.com/QuantumDAG/QDAG/util/panics"
)

var (
	log   = logger.RegisterSubSystem("HSCS")
	spawn = panics.GoroutineWrapperFunc(log)
)
