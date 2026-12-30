package main

import (
	"encoding/csv"
	"fmt"
	"os"
	"strconv"
	"strings"
	"sync"

	"github.com/QuantumDAG/QDAG/v2/cmd/qdagstratum/bridge"
	"github.com/QuantumDAG/QDAG/v2/domain/consensus/processes/coinbasemanager"
	"github.com/QuantumDAG/QDAG/v2/domain/consensus/utils/constants"
	"github.com/QuantumDAG/QDAG/v2/domain/dagconfig"
	"github.com/pkg/errors"
)

const blocksCSVSuffix = "_blocks.csv"

// priceUSDT is the price of one QDAG in USDT. QuantumDAG is not listed on any exchange yet, so it is 0.
const priceUSDT = 0.0

var blocksCSVHeader = []string{
	"time_utc", "block_hash", "daa_score", "wallet", "worker", "subsidy_qdag", "price_usdt", "value_usdt",
}

// blockCSV appends a row for every found block to a CSV file.
type blockCSV struct {
	params *dagconfig.Params
	lock   sync.Mutex
	file   *os.File
}

// openBlockCSV opens the CSV file at path for appending, and writes the header when the file is empty.
func openBlockCSV(path string, params *dagconfig.Params) (*blockCSV, error) {
	file, err := os.OpenFile(path, os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0o600)
	if err != nil {
		return nil, errors.Wrap(err, "error opening the CSV file of found blocks")
	}
	b := &blockCSV{params: params, file: file}
	info, err := file.Stat()
	if err == nil && info.Size() == 0 {
		err = b.writeRow(blocksCSVHeader)
	}
	if err != nil {
		_ = file.Close()
		return nil, errors.Wrapf(err, "error preparing %s", path)
	}
	return b, nil
}

func (b *blockCSV) close() error {
	b.lock.Lock()
	defer b.lock.Unlock()
	return b.file.Close()
}

func (b *blockCSV) add(block bridge.FoundBlock) error {
	subsidy := coinbasemanager.BlockSubsidy(b.params, block.DAAScore)
	value := float64(subsidy) / constants.SompiPerQuantumDAG * priceUSDT
	return b.writeRow([]string{
		block.Time.UTC().Format("2006-01-02T15:04:05.000Z"),
		block.Hash.String(),
		strconv.FormatUint(block.DAAScore, 10),
		block.Wallet,
		spreadsheetText(block.Worker),
		fmt.Sprintf("%d.%08d", subsidy/constants.SompiPerQuantumDAG, subsidy%constants.SompiPerQuantumDAG),
		strconv.FormatFloat(priceUSDT, 'f', -1, 64),
		strconv.FormatFloat(value, 'f', -1, 64),
	})
}

// writeRow writes the row to the file at once, so a crash later cannot lose it.
func (b *blockCSV) writeRow(row []string) error {
	b.lock.Lock()
	defer b.lock.Unlock()
	w := csv.NewWriter(b.file)
	if err := w.Write(row); err != nil {
		return err
	}
	w.Flush()
	return w.Error()
}

// spreadsheetText keeps a spreadsheet from running s, a name the miner chose, as a formula.
func spreadsheetText(s string) string {
	if s != "" && strings.ContainsRune("=+-@", rune(s[0])) {
		return "'" + s
	}
	return s
}
