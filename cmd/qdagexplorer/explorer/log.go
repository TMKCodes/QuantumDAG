package explorer

import (
	"fmt"

	"github.com/QuantumDAG/QDAG/v2/infrastructure/logger"
	"github.com/QuantumDAG/QDAG/v2/util/panics"
)

var (
	log   = logger.RegisterSubSystem("EXPL")
	spawn = panics.GoroutineWrapperFunc(log)
)

// databaseLogger puts the database's messages in the log. Without it they go to the standard error.
type databaseLogger struct{}

func (databaseLogger) Infof(format string, args ...any)  { log.Debugf("Database: "+format, args...) }
func (databaseLogger) Errorf(format string, args ...any) { log.Errorf("Database: "+format, args...) }

// Fatalf must not return: the database calls it when going on would damage it.
func (databaseLogger) Fatalf(format string, args ...any) {
	panic(fmt.Sprintf("the index's database failed: "+format, args...))
}
