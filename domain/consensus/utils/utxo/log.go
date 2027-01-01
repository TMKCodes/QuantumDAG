package utxo

import (
	"github.com/QuantumDAG/QDAG/infrastructure/logger"
	"github.com/QuantumDAG/QDAG/util/panics"
)

var (
	log   = logger.RegisterSubSystem("UTXO")
	spawn = panics.GoroutineWrapperFunc(log)
)
