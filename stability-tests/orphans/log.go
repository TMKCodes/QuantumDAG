package main

import (
	"github.com/QuantumDAG/GDAG/v2/infrastructure/logger"
)

var (
	backendLog = logger.NewBackend()
	log        = backendLog.Logger("ORPH")
)
