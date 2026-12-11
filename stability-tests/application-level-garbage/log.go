package main

import (
	"github.com/QuantumDAG/GDAG/v2/infrastructure/logger"
	"github.com/QuantumDAG/GDAG/v2/util/panics"
)

var (
	backendLog = logger.NewBackend()
	log        = backendLog.Logger("APLG")
	spawn      = panics.GoroutineWrapperFunc(log)
)
