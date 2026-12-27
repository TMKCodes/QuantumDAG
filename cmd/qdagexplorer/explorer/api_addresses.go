package explorer

import (
	"bytes"
	"encoding/csv"
	"fmt"
	"maps"
	"net/http"
	"slices"
	"strconv"
	"time"

	"github.com/QuantumDAG/QDAG/v2/app/appmessage"
	"github.com/QuantumDAG/QDAG/v2/domain/consensus/model/externalapi"
	"github.com/QuantumDAG/QDAG/v2/domain/consensus/utils/constants"
	"github.com/QuantumDAG/QDAG/v2/infrastructure/network/rpcclient"
)

const (
	maxTransactionsPerPage = 500
	maxCoinsPerAnswer      = 100_000
	maxBalancesInAnswer    = 1_000_000
	maxBalancesPerPage     = 1000
	// maxSkippedTransactions bounds offset, as every skipped entry is read. The "after" parameter has no such end.
	maxSkippedTransactions = 1_000_000
)

func (e *Explorer) scriptOf(c *call) (*externalapi.ScriptPublicKey, error) {
	return e.parseAddress(c.PathValue("address"))
}

func (e *Explorer) getBalance(c *call) (*answer, error) {
	script, err := e.scriptOf(c)
	if err != nil {
		return nil, err
	}
	record, err := c.view.Address(script)
	if err != nil {
		return nil, err
	}
	balance := uint64(0)
	if record != nil {
		balance = record.Balance
	}
	return &answer{value: &balanceJSON{Address: c.PathValue("address"), Balance: balance}}, nil
}

type balanceJSON struct {
	Address string `json:"address"`
	Balance uint64 `json:"balance"`
}

type addressJSON struct {
	Address      string `json:"address"`
	Type         string `json:"type"`
	Tag          string `json:"tag"`
	Balance      uint64 `json:"balance"`
	Coins        uint64 `json:"coins"`
	Transactions uint64 `json:"transactions"`
	Received     uint64 `json:"received"`
	Sent         uint64 `json:"sent"`
	FirstSeen    int64  `json:"firstSeen"`
	LastSeen     int64  `json:"lastSeen"`
	Yesterday    uint64 `json:"yesterdayBalance"`
}

func (e *Explorer) getAddress(c *call) (*answer, error) {
	script, err := e.scriptOf(c)
	if err != nil {
		return nil, err
	}
	address := c.PathValue("address")
	_, class := e.addressOf(script)
	result := &addressJSON{Address: address, Type: class, Tag: e.config.Tags[address]}
	record, err := c.view.Address(script)
	if err != nil {
		return nil, err
	}
	if record != nil {
		result.Balance, result.Coins, result.Transactions = record.Balance, record.Coins, record.Transactions
		result.Received, result.Sent = record.Received, record.Sent
		id := scriptIDOf(script)
		if result.Yesterday, err = c.view.balanceAt(id, yesterday()); err != nil {
			return nil, err
		}
		for _, end := range []struct {
			reverse bool
			time    *int64
		}{{false, &result.LastSeen}, {true, &result.FirstSeen}} {
			err := c.view.scanPrefix(key(keyHistory, id[:]), end.reverse, func(_, value []byte) (bool, error) {
				d := decoder{data: value}
				*end.time = int64(d.uint())
				return false, d.err
			})
			if err != nil {
				return nil, err
			}
		}
	}
	return &answer{value: result}, nil
}

type historyEntryJSON struct {
	TransactionID string `json:"transaction_id"`
	Time          int64  `json:"time"`
	Received      uint64 `json:"received"`
	Sent          uint64 `json:"sent"`
	Confirmations uint64 `json:"confirmations"`
	IsCoinbase    bool   `json:"is_coinbase"`
}

type historyJSON struct {
	Transactions []*historyEntryJSON `json:"transactions"`
	// Next continues the list as the after parameter; empty at its end
	Next string `json:"next"`
}

func (e *Explorer) getHistory(c *call) (*answer, error) {
	script, err := e.scriptOf(c)
	if err != nil {
		return nil, err
	}
	limit, err := c.number("limit", 25, 1, maxTransactionsPerPage)
	if err != nil {
		return nil, err
	}
	offset, err := c.number("offset", 0, 0, maxSkippedTransactions)
	if err != nil {
		return nil, err
	}
	after, err := pageCursorOf(c)
	if err != nil {
		return nil, err
	}
	entries, err := c.view.History(script, after, int(offset), int(limit))
	if err != nil {
		return nil, err
	}
	tip, err := tipScore(c.view)
	if err != nil {
		return nil, err
	}
	result := &historyJSON{Transactions: make([]*historyEntryJSON, len(entries))}
	for i, entry := range entries {
		result.Transactions[i] = &historyEntryJSON{
			TransactionID: entry.TransactionID.String(), Time: entry.Time, Received: entry.Received, Sent: entry.Sent,
			Confirmations: tip - min(tip, entry.BlueScore) + 1,
		}
		if entry.Sent == 0 {
			body, err := lookup(c.view, transactionKey(entry.TransactionID, partBody), decodeTransaction)
			if err != nil {
				return nil, err
			}
			result.Transactions[i].IsCoinbase = body != nil && isCoinbase(body.DomainTransaction)
		}
	}
	if len(entries) == int(limit) {
		last := entries[len(entries)-1]
		result.Next = pageCursor(last.BlueScore, last.TransactionID)
	}
	return &answer{value: result}, nil
}

func (e *Explorer) getFullTransactions(c *call) (*answer, error) {
	limit, err := c.number("limit", 50, 1, maxTransactionsPerPage)
	if err != nil {
		return nil, err
	}
	offset, err := c.number("offset", 0, 0, maxSkippedTransactions)
	if err != nil {
		return nil, err
	}
	return e.fullTransactions(c, int(offset), int(limit))
}

func (e *Explorer) getFullTransactionsPaged(c *call) (*answer, error) {
	page, err := c.number("page", 1, 1, maxSkippedTransactions)
	if err != nil {
		return nil, err
	}
	perPage, err := c.number("items_per_page", 50, 1, maxTransactionsPerPage)
	if err != nil {
		return nil, err
	}
	if (page-1)*perPage > maxSkippedTransactions {
		return nil, badRequest("That is too far back. Use /addresses/{address}/history with after")
	}
	return e.fullTransactions(c, int((page-1)*perPage), int(perPage))
}

func (e *Explorer) fullTransactions(c *call, offset, limit int) (*answer, error) {
	script, err := e.scriptOf(c)
	if err != nil {
		return nil, err
	}
	options, err := transactionOptionsOf(c)
	if err != nil {
		return nil, err
	}
	entries, err := c.view.History(script, nil, offset, limit)
	if err != nil {
		return nil, err
	}
	ids := make([]Hash, len(entries))
	for i, entry := range entries {
		ids[i] = entry.TransactionID
	}
	return e.transactionsAnswer(c, ids, options)
}

type receivedAndSpentJSON struct {
	Received string  `json:"tx_received"`
	Spent    *string `json:"tx_spent"`
}

// getReceivedAndSpent is the oldest of the address endpoints: which transaction paid the address and which spent that.
func (e *Explorer) getReceivedAndSpent(c *call) (*answer, error) {
	script, err := e.scriptOf(c)
	if err != nil {
		return nil, err
	}
	entries, err := c.view.History(script, nil, 0, maxTransactionsPerPage)
	if err != nil {
		return nil, err
	}
	result := []*receivedAndSpentJSON{}
	for _, entry := range entries {
		body, err := lookup(c.view, transactionKey(entry.TransactionID, partBody), decodeTransaction)
		if err != nil {
			return nil, err
		}
		if entry.Received == 0 || body == nil {
			continue
		}
		for i, output := range body.Outputs {
			if !output.ScriptPublicKey.Equal(script) || len(result) == maxTransactionsPerPage {
				continue
			}
			pair := &receivedAndSpentJSON{Received: entry.TransactionID.String()}
			spender, spent, err := c.view.Spender(entry.TransactionID, uint32(i))
			if err != nil {
				return nil, err
			}
			if spent {
				id := spender.String()
				pair.Spent = &id
			}
			result = append(result, pair)
		}
	}
	return &answer{value: map[string]any{"transactions": result}}, nil
}

func (e *Explorer) getTransactionsCount(c *call) (*answer, error) {
	script, err := e.scriptOf(c)
	if err != nil {
		return nil, err
	}
	record, err := c.view.Address(script)
	if err != nil {
		return nil, err
	}
	total := uint64(0)
	if record != nil {
		total = record.Transactions
	}
	return &answer{value: map[string]uint64{"total": total}}, nil
}

type utxoJSON struct {
	Address   string        `json:"address"`
	Outpoint  outpointJSON  `json:"outpoint"`
	UTXOEntry utxoEntryJSON `json:"utxoEntry"`
}

type utxoEntryJSON struct {
	Amount          string              `json:"amount"`
	ScriptPublicKey scriptPublicKeyJSON `json:"scriptPublicKey"`
	BlockDAAScore   string              `json:"blockDaaScore"`
	IsCoinbase      bool                `json:"isCoinbase"`
}

func (e *Explorer) getUTXOs(c *call) (*answer, error) {
	script, err := e.scriptOf(c)
	if err != nil {
		return nil, err
	}
	limit, err := c.number("limit", maxCoinsPerAnswer, 1, maxCoinsPerAnswer)
	if err != nil {
		return nil, err
	}
	coins, err := c.view.Coins(script, nil, int(limit))
	if err != nil {
		return nil, err
	}
	address, scriptHex := c.PathValue("address"), fmt.Sprintf("%x", script.Script)
	utxos := make([]*utxoJSON, len(coins))
	for i, coin := range coins {
		utxos[i] = &utxoJSON{
			Address:  address,
			Outpoint: outpointJSON{TransactionID: coin.TransactionID.String(), Index: coin.Index},
			UTXOEntry: utxoEntryJSON{
				Amount:          strconv.FormatUint(coin.Amount, 10),
				ScriptPublicKey: scriptPublicKeyJSON{Version: script.Version, ScriptPublicKey: scriptHex},
				BlockDAAScore:   strconv.FormatUint(coin.DAAScore, 10), IsCoinbase: coin.IsCoinbase,
			},
		}
	}
	return &answer{value: utxos}, nil
}

type pendingJSON struct {
	TransactionID string `json:"transaction_id"`
	Received      uint64 `json:"received"`
	IsSending     bool   `json:"is_sending"`
	Fee           uint64 `json:"fee"`
}

// getPending lists the address's transactions that wait in the node's mempool. The orphans there are left out: among
// them are transactions that came after the block they are in, and stay for a while.
func (e *Explorer) getPending(c *call) (*answer, error) {
	script, err := e.scriptOf(c)
	if err != nil {
		return nil, err
	}
	response, err := nodeCall(c.Context(), e.node, func(client *rpcclient.RPCClient) (*appmessage.GetMempoolEntriesByAddressesResponseMessage, error) {
		return client.GetMempoolEntriesByAddresses([]string{c.PathValue("address")}, false, false)
	})
	if err != nil {
		return nil, nodeError(err, http.StatusBadRequest)
	}
	scriptHex := fmt.Sprintf("%x", script.Script)
	pending := map[string]*pendingJSON{}
	add := func(entries []*appmessage.MempoolEntry, isSending bool) {
		for _, entry := range entries {
			if entry.Transaction == nil || entry.Transaction.VerboseData == nil {
				continue
			}
			id := entry.Transaction.VerboseData.TransactionID
			if _, ok := pending[id]; !ok {
				pending[id] = &pendingJSON{TransactionID: id, Fee: entry.Fee}
				for _, output := range entry.Transaction.Outputs {
					if output.ScriptPublicKey.Script == scriptHex {
						pending[id].Received += output.Amount
					}
				}
			}
			pending[id].IsSending = pending[id].IsSending || isSending
		}
	}
	for _, byAddress := range response.Entries {
		add(byAddress.Sending, true)
		add(byAddress.Receiving, false)
	}
	result := make([]*pendingJSON, 0, len(pending))
	for _, id := range slices.Sorted(maps.Keys(pending)) {
		result = append(result, pending[id])
	}
	return &answer{value: result, fromNode: true}, nil
}

type dayBalanceJSON struct {
	Date    string `json:"date"`
	Balance uint64 `json:"balance"`
}

func dateOf(day uint32) string {
	return time.UnixMilli(int64(day) * millisecondsPerDay).UTC().Format(time.DateOnly)
}

func (e *Explorer) getBalanceHistory(c *call) (*answer, error) {
	script, err := e.scriptOf(c)
	if err != nil {
		return nil, err
	}
	days, err := c.view.BalanceHistory(script, 3660)
	if err != nil {
		return nil, err
	}
	result := []*dayBalanceJSON{}
	for _, day := range days {
		date := ""
		if day.Day != 0 {
			date = dateOf(day.Day)
		}
		result = append(result, &dayBalanceJSON{Date: date, Balance: day.Balance})
	}
	return &answer{value: result, maxAge: 10}, nil
}

func yesterday() uint32 { return uint32(time.Now().UnixMilli()/millisecondsPerDay) - 1 }

// eachBalance calls visit with the balances from offset on, the largest first. Scripts without an address, which few
// holders have, are counted but have an empty address.
func (e *Explorer) eachBalance(view *View, offset, limit int, visit func(address string, balance uint64, id scriptID) error) error {
	position := 0
	return view.scanRich(func(balance uint64, id scriptID) (bool, error) {
		if position >= offset+limit {
			return false, nil
		}
		position++
		if position <= offset {
			return true, nil
		}
		record, err := view.address(id)
		if err != nil {
			return false, err
		}
		address := ""
		if record != nil {
			address, _ = e.addressOf(record.Script)
		}
		return true, visit(address, balance, id)
	})
}

func pageOf(c *call, fallback, highest uint64) (offset, limit int, err error) {
	page, err := c.number("page", 1, 1, 10_000_000)
	if err != nil {
		return 0, 0, err
	}
	perPage, err := c.number("items_per_page", fallback, 1, highest)
	if err != nil {
		return 0, 0, err
	}
	return int((page - 1) * perPage), int(perPage), nil
}

func (e *Explorer) balancesJSON(c *call, offset, limit int) (*answer, error) {
	balances := []*balanceJSON{}
	err := e.eachBalance(c.view, offset, limit, func(address string, balance uint64, _ scriptID) error {
		if address != "" {
			balances = append(balances, &balanceJSON{Address: address, Balance: balance})
		}
		return nil
	})
	return &answer{value: map[string]any{"balances": balances}, maxAge: 10}, err
}

func (e *Explorer) getBalancesJSON(c *call) (*answer, error) {
	return e.balancesJSON(c, 0, maxBalancesInAnswer)
}

func (e *Explorer) getBalancesJSONPaged(c *call) (*answer, error) {
	offset, limit, err := pageOf(c, 10, maxBalancesPerPage)
	if err != nil {
		return nil, err
	}
	return e.balancesJSON(c, offset, limit)
}

// balancesCSV writes address and balance; with day also the balance at the end of that day.
func (e *Explorer) balancesCSV(c *call, offset, limit int, now bool, day *uint32) (*answer, error) {
	var body bytes.Buffer
	switch {
	case now && day != nil:
		body.WriteString("Address,Balance,YesterdayBalance\n")
	default:
		body.WriteString("Address,Balance\n")
	}
	err := e.eachBalance(c.view, offset, limit, func(address string, balance uint64, id scriptID) error {
		if address == "" {
			return nil
		}
		body.WriteString(address)
		if now {
			fmt.Fprintf(&body, ",%d", balance)
		}
		if day != nil {
			before, err := c.view.balanceAt(id, *day)
			if err != nil {
				return err
			}
			fmt.Fprintf(&body, ",%d", before)
		}
		body.WriteByte('\n')
		return nil
	})
	return &answer{body: body.Bytes(), contentType: "text/csv; charset=utf-8", maxAge: 10}, err
}

func (e *Explorer) getBalancesCSV(c *call) (*answer, error) {
	return e.balancesCSV(c, 0, maxBalancesInAnswer, true, nil)
}

func (e *Explorer) getBalancesCSVPaged(c *call) (*answer, error) {
	offset, limit, err := pageOf(c, 10, maxBalancesPerPage)
	if err != nil {
		return nil, err
	}
	return e.balancesCSV(c, offset, limit, true, nil)
}

func (e *Explorer) getBalancesCSVPagedWithYesterday(c *call) (*answer, error) {
	offset, limit, err := pageOf(c, 10, 100)
	if err != nil {
		return nil, err
	}
	day := yesterday()
	return e.balancesCSV(c, offset, limit, true, &day)
}

func (e *Explorer) getBalancesCSVYesterday(c *call) (*answer, error) {
	day := yesterday()
	return e.balancesCSV(c, 0, maxBalancesInAnswer, false, &day)
}

type richEntryJSON struct {
	Rank      int    `json:"rank"`
	Address   string `json:"address"`
	Type      string `json:"type"`
	Tag       string `json:"tag"`
	Balance   uint64 `json:"balance"`
	Yesterday uint64 `json:"yesterdayBalance"`
}

func (e *Explorer) getRichList(c *call) (*answer, error) {
	offset, limit, err := pageOf(c, 50, 200)
	if err != nil {
		return nil, err
	}
	state, err := c.view.State()
	if err != nil {
		return nil, err
	}
	entries := []*richEntryJSON{}
	day := yesterday()
	err = e.eachBalance(c.view, offset, limit, func(address string, balance uint64, id scriptID) error {
		entry := &richEntryJSON{Rank: offset + len(entries) + 1, Address: address, Tag: e.config.Tags[address], Balance: balance}
		record, err := c.view.address(id)
		if err != nil || record == nil {
			return err
		}
		_, entry.Type = e.addressOf(record.Script)
		entry.Yesterday, err = c.view.balanceAt(id, day)
		entries = append(entries, entry)
		return err
	})
	supply := uint64(0)
	if state != nil {
		supply = state.Supply
	}
	return &answer{value: map[string]any{"addresses": entries, "supply": supply}, maxAge: 5}, err
}

type balancesSummaryJSON struct {
	TotalAddresses uint64            `json:"total_addresses"`
	HoldingSompi   map[string]uint64 `json:"holding_sompi"`
	Ranges         map[string]uint64 `json:"ranges"`
}

// getBalancesSummary counts the holders. The tiers exclude each other: top100 is what the 11th to the 100th hold.
func (e *Explorer) getBalancesSummary(c *call) (*answer, error) {
	result := &balancesSummaryJSON{
		HoldingSompi: map[string]uint64{"top10": 0, "top100": 0, "top1000": 0, "top10000": 0},
		Ranges:       map[string]uint64{"gt_10m": 0, "gt_1m": 0, "gt_100k": 0, "gt_10k": 0, "gt_1k": 0, "lt_1k": 0},
	}
	err := c.view.scanRich(func(balance uint64, _ scriptID) (bool, error) {
		result.TotalAddresses++
		switch rank := result.TotalAddresses; {
		case rank <= 10:
			result.HoldingSompi["top10"] += balance
		case rank <= 100:
			result.HoldingSompi["top100"] += balance
		case rank <= 1000:
			result.HoldingSompi["top1000"] += balance
		case rank <= 10_000:
			result.HoldingSompi["top10000"] += balance
		}
		switch coins := balance / constants.SompiPerQuantumDAG; {
		case coins >= 10_000_000:
			result.Ranges["gt_10m"]++
		case coins >= 1_000_000:
			result.Ranges["gt_1m"]++
		case coins >= 100_000:
			result.Ranges["gt_100k"]++
		case coins >= 10_000:
			result.Ranges["gt_10k"]++
		case coins >= 1000:
			result.Ranges["gt_1k"]++
		default:
			result.Ranges["lt_1k"]++
		}
		return true, nil
	})
	return &answer{value: result, maxAge: 60}, err
}

type countAndSompiJSON struct {
	Addresses uint64 `json:"addresses"`
	Sompi     uint64 `json:"sompi"`
}

// addressTypes are the names of the script classes in the types summary.
var addressTypes = map[string]string{
	"pubkey": "schnorr", "pubkeyecdsa": "ecdsa", "pubkeyhash": "schnorr_hash", "pubkeyhashecdsa": "ecdsa_hash",
	"pubkeyhashmldsa44": "mldsa44", "pubkeyhashmldsa65": "mldsa65", "pubkeyhashmldsa87": "mldsa87", "scripthash": "p2sh", "multisig": "multisig", "multisigecdsa": "multisig",
	"multisigpkh": "multisig_hash", "multisigpkhecdsa": "multisig_hash",
}

func (e *Explorer) getAddressTypes(c *call) (*answer, error) {
	total := &countAndSompiJSON{}
	types := map[string]*countAndSompiJSON{"other": {}}
	for _, name := range addressTypes {
		types[name] = &countAndSompiJSON{}
	}
	err := c.view.scanPrefix([]byte{keyAddress}, false, func(_, value []byte) (bool, error) {
		record, err := decodeAddressRecord(value)
		if err != nil {
			return false, err
		}
		if record.Balance == 0 {
			return true, nil
		}
		_, class := e.addressOf(record.Script)
		name, ok := addressTypes[class]
		if !ok {
			name = "other"
		}
		types[name].Addresses++
		types[name].Sompi += record.Balance
		total.Addresses++
		total.Sompi += record.Balance
		return true, nil
	})
	return &answer{value: map[string]any{"total": total, "types": types}, maxAge: 60}, err
}

func (e *Explorer) getTags(*call) (*answer, error) {
	var body bytes.Buffer
	writer := csv.NewWriter(&body)
	for _, address := range slices.Sorted(maps.Keys(e.config.Tags)) {
		if err := writer.Write([]string{address, e.config.Tags[address]}); err != nil {
			return nil, err
		}
	}
	writer.Flush()
	return &answer{body: body.Bytes(), contentType: "text/csv; charset=utf-8", maxAge: 300}, writer.Error()
}
