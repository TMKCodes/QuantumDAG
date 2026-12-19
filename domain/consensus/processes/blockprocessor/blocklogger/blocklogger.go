// Copyright (c) 2015-2017 The btcsuite developers
// Use of this source code is governed by an ISC
// license that can be found in the LICENSE file.

package blocklogger

import (
	"fmt"
	"time"

	"github.com/QuantumDAG/QDAG/v2/domain/consensus/datastructures/consensusstatestore"
	"github.com/QuantumDAG/QDAG/v2/domain/consensus/model/externalapi"
	"github.com/QuantumDAG/QDAG/v2/util/mstime"
)

// BlockLogger is a type tracking the amount of blocks/headers/transactions to log the time it took to receive them
type BlockLogger struct {
	receivedLogBlocks       int64
	receivedLogHeaders      int64
	receivedLogTransactions int64
	lastBlockLogTime        time.Time
}

// NewBlockLogger creates a new instance with zeroed blocks/headers/transactions/time counters.
func NewBlockLogger() *BlockLogger {
	return &BlockLogger{
		receivedLogBlocks:       0,
		receivedLogHeaders:      0,
		receivedLogTransactions: 0,
		lastBlockLogTime:        time.Now(),
	}
}

// LogBlock logs a new block blue score as an information message
// to show progress to the user. In order to prevent spam, it limits logging to
// one message every 10 seconds with duration and totals included.
func (bl *BlockLogger) LogBlock(block *externalapi.DomainBlock) {
	if len(block.Transactions) == 0 {
		bl.receivedLogHeaders++
	} else {
		bl.receivedLogBlocks++
	}

	bl.receivedLogTransactions += int64(len(block.Transactions))

	now := time.Now()
	duration := now.Sub(bl.lastBlockLogTime)
	if duration < time.Second*1 {
		return
	}

	// Truncate the duration to 10s of milliseconds.
	truncatedDuration := duration.Round(10 * time.Millisecond)

	// Log information about new block blue score.
	blockStr := "blocks"
	if bl.receivedLogBlocks == 1 {
		blockStr = "block"
	}

	txStr := "transactions"
	if bl.receivedLogTransactions == 1 {
		txStr = "transaction"
	}

	headerStr := "headers"
	if bl.receivedLogBlocks == 1 {
		headerStr = "header"
	}

	// Virtual UTXO lookups since the last line: how many the caches answered (coins found, coins known
	// to be spent), and how many reached the database, found or not, with their summed database time.
	lookups := consensusstatestore.TakeVirtualUTXOLookupStats()
	lookupsStr := ""
	if lookups.CacheHits+lookups.AbsentHits+lookups.DBFound+lookups.DBNotFound > 0 {
		lookupsStr = fmt.Sprintf("; UTXO lookups: %d cached, %d known spent, %d read, %d absent, %s in the database",
			lookups.CacheHits, lookups.AbsentHits, lookups.DBFound, lookups.DBNotFound,
			lookups.DBTime.Round(time.Millisecond))
	}

	log.Infof("Processed %d %s and %d %s in the last %s (%d %s, %s)%s",
		bl.receivedLogBlocks, blockStr, bl.receivedLogHeaders, headerStr, truncatedDuration, bl.receivedLogTransactions,
		txStr, mstime.UnixMilliseconds(block.Header.TimeInMilliseconds()), lookupsStr)

	bl.receivedLogBlocks = 0
	bl.receivedLogHeaders = 0
	bl.receivedLogTransactions = 0
	bl.lastBlockLogTime = now
}
