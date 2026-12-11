package reachabilitymanager_test

import (
	"os"
	"testing"

	"github.com/QuantumDAG/QDAG/v2/infrastructure/logger"
)

const logLevel = logger.LevelWarn

func TestMain(m *testing.M) {
	logger.SetLogLevels(logLevel)
	logger.InitLogStdout(logLevel)
	os.Exit(m.Run())
}
