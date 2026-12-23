package main

import (
	"os"

	"github.com/QuantumDAG/QDAG/v2/infrastructure/logger"
	"github.com/QuantumDAG/QDAG/v2/util/panics"
)

var (
	backendLog = logger.NewBackend()
	log        = backendLog.Logger("FORK")
	spawn      = panics.GoroutineWrapperFunc(log)
)

func initLog() error {
	log.SetLevel(logger.LevelInfo)
	if err := backendLog.AddLogWriter(os.Stdout, logger.LevelInfo); err != nil {
		return err
	}
	return backendLog.Run()
}
