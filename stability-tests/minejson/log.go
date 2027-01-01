package main

import (
	"github.com/QuantumDAG/QDAG/infrastructure/logger"
)

var (
	backendLog = logger.NewBackend()
	log        = backendLog.Logger("MNJS")
)
