package main

import (
	"github.com/QuantumDAG/QDAG/v2/infrastructure/logger"
)

var (
	backendLog = logger.NewBackend()
	log        = backendLog.Logger("RPIC")
)
