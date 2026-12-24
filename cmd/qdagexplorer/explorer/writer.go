package explorer

import (
	"encoding/json"
	"math"
	"math/big"

	"github.com/QuantumDAG/QDAG/v2/app/appmessage"
	"github.com/QuantumDAG/QDAG/v2/domain/consensus/model/externalapi"
	"github.com/QuantumDAG/QDAG/v2/domain/consensus/utils/consensushashing"
	"github.com/QuantumDAG/QDAG/v2/domain/consensus/utils/subnetworks"
	"github.com/QuantumDAG/QDAG/v2/util/difficulty"
	"github.com/cockroachdb/pebble/v2"
	"github.com/pkg/errors"
)

const (
	millisecondsPerHour = 3_600_000
	millisecondsPerDay  = 24 * millisecondsPerHour
)

// errInconsistent means the index and the node's answer do not fit together, which no later answer can repair.
var errInconsistent = errors.New("the index does not fit the node's chain")

// writer collects the changes of one batch. The index reads and writes the same addresses and hours over and over -
// a miner's in every block - so those are kept in memory and written once, when the batch is committed.
type writer struct {
	store *Store
	view  *View // the database before this batch
	batch *pebble.Batch
	state *State

	accepted  map[Hash]struct{} // payments of this batch
	addresses map[scriptID]*openAddress
	hours     map[uint32]*HourStats
	powMax    *big.Int
	day       uint32
}

type openAddress struct {
	AddressRecord
	// before is the balance in the rich list on disk, if it is there.
	before     uint64
	isListed   bool
	isStored   bool
	isNewToday bool // the balance changed since the last write of the day's balance
}

func newWriter(store *Store, state *State, powMax *big.Int) *writer {
	copied := *state
	copied.Gaps = append([]Gap(nil), state.Gaps...)
	return &writer{
		store: store, view: &View{reader: store.db}, batch: store.db.NewBatch(), state: &copied,
		accepted: make(map[Hash]struct{}), addresses: make(map[scriptID]*openAddress), hours: make(map[uint32]*HourStats), powMax: powMax,
	}
}

func (w *writer) discard() { _ = w.batch.Close() }

func (w *writer) set(k, value []byte) error { return w.batch.Set(k, value, nil) }

func (w *writer) delete(k []byte) error { return w.batch.Delete(k, nil) }

// commit writes the batch and returns the state it leads to.
func (w *writer) commit() (*State, error) {
	defer w.discard()
	if err := w.writeDayBalances(); err != nil {
		return nil, err
	}
	for id, address := range w.addresses {
		if address.isListed && (address.before != address.Balance || address.Transactions == 0 && address.Balance == 0) {
			if err := w.delete(richKey(address.before, id)); err != nil {
				return nil, err
			}
		}
		if address.Balance != 0 && (!address.isListed || address.before != address.Balance) {
			if err := w.set(richKey(address.Balance, id), nil); err != nil {
				return nil, err
			}
		}
		// An address only undone transactions paid was never there.
		if address.Transactions == 0 && address.Coins == 0 && address.Received == 0 {
			if address.isStored {
				w.state.Addresses--
				if err := w.delete(key(keyAddress, id[:])); err != nil {
					return nil, err
				}
			}
			continue
		}
		if !address.isStored {
			w.state.Addresses++
		}
		if err := w.set(key(keyAddress, id[:]), address.encode()); err != nil {
			return nil, err
		}
	}
	for hour, stats := range w.hours {
		if err := w.set(key(keyHour, be32(hour)), stats.encodeValue()); err != nil {
			return nil, err
		}
	}
	state, err := json.Marshal(w.state)
	if err != nil {
		return nil, errors.WithStack(err)
	}
	if err := w.set([]byte{keyState}, state); err != nil {
		return nil, err
	}
	// Not synced: a crash of the machine loses the last batches together with the state that says they were
	// applied, and the node serves them again.
	if err := w.batch.Commit(pebble.NoSync); err != nil {
		return nil, errors.WithStack(err)
	}
	return w.state, nil
}

func (w *writer) address(script *externalapi.ScriptPublicKey) (*openAddress, scriptID, error) {
	id := scriptIDOf(script)
	if address, ok := w.addresses[id]; ok {
		return address, id, nil
	}
	record, err := w.view.address(id)
	if err != nil {
		return nil, id, err
	}
	address := &openAddress{AddressRecord: AddressRecord{Script: script}}
	if record != nil {
		address.AddressRecord, address.isStored = *record, true
		address.before, address.isListed = record.Balance, record.Balance != 0
	}
	w.addresses[id] = address
	return address, id, nil
}

func (w *writer) addCoin(id scriptID, address *openAddress, o outpoint, coin *Coin) error {
	address.Balance += coin.Amount
	address.Coins++
	address.isNewToday = true
	w.state.Supply += coin.Amount
	e := make(encoder, 0, 24)
	e.uint(coin.Amount)
	e.uint(coin.DAAScore)
	e.bool(coin.IsCoinbase)
	return w.set(key(keyCoin, id[:], o[:]), e)
}

func (w *writer) removeCoin(id scriptID, address *openAddress, o outpoint, amount uint64) error {
	if address.Balance < amount || address.Coins == 0 || w.state.Supply < amount {
		return errors.Wrapf(errInconsistent, "a coin of %d is spent from a balance of %d", amount, address.Balance)
	}
	address.Balance -= amount
	address.Coins--
	address.isNewToday = true
	w.state.Supply -= amount
	return w.delete(key(keyCoin, id[:], o[:]))
}

// importCoin adds a coin of the pruning point's UTXO set.
func (w *writer) importCoin(transactionID Hash, index uint32, coin *Coin) error {
	address, id, err := w.address(coin.Script)
	if err != nil {
		return err
	}
	return w.addCoin(id, address, outpointOf(transactionID, index), coin)
}

func (w *writer) writeDayBalances() error {
	for id, address := range w.addresses {
		if !address.isNewToday {
			continue
		}
		address.isNewToday = false
		e := make(encoder, 0, 10)
		e.uint(address.Balance)
		if err := w.set(key(keyDayBalance, id[:], be32(w.day)), e); err != nil {
			return err
		}
	}
	return nil
}

func (w *writer) enterDay(time int64) error {
	day := uint32(time / millisecondsPerDay)
	if day == w.day {
		return nil
	}
	if err := w.writeDayBalances(); err != nil {
		return err
	}
	w.day = day
	return nil
}

func (w *writer) hour(time int64) (*HourStats, error) {
	hour := uint32(time / millisecondsPerHour)
	if stats, ok := w.hours[hour]; ok {
		return stats, nil
	}
	stats, err := lookup(w.view, key(keyHour, be32(hour)), func(data []byte) (*HourStats, error) { return decodeHourStats(hour, data) })
	if err != nil {
		return nil, err
	}
	if stats == nil {
		stats = &HourStats{Hour: hour}
	}
	w.hours[hour] = stats
	return stats, nil
}

// difficultyOf is the proof of work of a block as a multiple of the easiest there is, as the node reports it.
func difficultyOf(powMax *big.Int, bits uint32) float64 {
	target := difficulty.CompactToBig(bits)
	if target.Sign() <= 0 {
		return 0
	}
	ratio, _ := new(big.Rat).SetFrac(powMax, target).Float64()
	return math.Round(ratio*100) / 100
}

// flow is what one transaction moves at one address.
type flow struct {
	id             scriptID
	address        *openAddress
	received, sent uint64
}

type flows []flow

func (f *flows) of(id scriptID, address *openAddress) *flow {
	for i := range *f {
		if (*f)[i].id == id {
			return &(*f)[i]
		}
	}
	*f = append(*f, flow{id: id, address: address})
	return &(*f)[len(*f)-1]
}

// apply adds the next block of the selected chain, with everything it merged.
func (w *writer) apply(update *appmessage.ChainUpdate) error {
	chainHash := hashOf(update.Hash)
	header := update.Header
	time := header.Timestamp.UnixMilliseconds()
	parent, err := ParseHash(w.state.Cursor)
	if err != nil {
		return err
	}
	if len(update.MergedBlocks) == 0 || hashOf(update.MergedBlocks[0].Hash) != parent {
		return errors.Wrapf(errInconsistent, "chain block %s does not follow %s", chainHash, w.state.Cursor)
	}
	if err := w.enterDay(time); err != nil {
		return err
	}
	stats, err := w.hour(time)
	if err != nil {
		return err
	}

	record := &ChainRecord{
		Parent: parent, DAAScore: header.DAAScore, BlueScore: header.BlueScore, Time: time,
		Merged: make([]MergedBlock, len(update.MergedBlocks)),
	}
	for i, merged := range update.MergedBlocks {
		record.Merged[i] = MergedBlock{Hash: hashOf(merged.Hash), IsRed: merged.IsRed}
		if err := w.applyMergedBlock(chainHash, record, stats, merged); err != nil {
			return errors.Wrapf(err, "block %s merged by %s", merged.Hash, chainHash)
		}
	}
	stats.ChainBlocks++
	stats.Supply = w.state.Supply

	w.state.Cursor, w.state.CursorTime = chainHash.String(), time
	w.state.CursorBlueScore, w.state.CursorDAAScore = header.BlueScore, header.DAAScore
	return w.set(scoreKey(keyChain, header.BlueScore, chainHash), record.encode())
}

func (w *writer) applyMergedBlock(chainHash Hash, chain *ChainRecord, stats *HourStats, merged *appmessage.ChainUpdateMergedBlock) error {
	hash := hashOf(merged.Hash)
	header := appmessage.BlockHeaderToDomainBlockHeader(&merged.Block.Header)
	time := header.TimeInMilliseconds()

	block := &BlockRecord{
		Header: header, SelectedParent: hashOf(merged.SelectedParentHash),
		MergeSetBlues: hashesOf(merged.MergeSetBlues), MergeSetReds: hashesOf(merged.MergeSetReds),
		TransactionIDs: make([]Hash, len(merged.Block.Transactions)),
	}
	blockDifficulty := difficultyOf(w.powMax, header.Bits())
	w.countBlock(stats, merged.IsRed, blockDifficulty, 1)
	if highest := w.state.HighestDifficulty; highest == nil || blockDifficulty > highest.Difficulty {
		w.state.HighestDifficulty = &DifficultyRecord{
			Hash: hash.String(), Time: time, Difficulty: blockDifficulty,
			DAAScore: header.DAAScore(), BlueScore: header.BlueScore(),
		}
	}

	transactionBlock := &TransactionBlock{Hash: hash, Time: time, BlueScore: header.BlueScore()}
	for i, message := range merged.Block.Transactions {
		transaction := appmessage.MsgTxToDomainTransaction(message)
		id := txIDOf(consensushashing.TransactionID(transaction))
		block.TransactionIDs[i] = id

		blockLink := append(transactionKey(id, partBlock), hash[:]...)
		if err := w.set(blockLink, transactionBlock.encodeValue()); err != nil {
			return err
		}
		if !merged.TransactionAcceptance[i].IsAccepted {
			if err := w.storeUnaccepted(id, transaction); err != nil {
				return errors.Wrapf(err, "transaction %s", id)
			}
			continue
		}
		acceptance := &Acceptance{
			AcceptingBlock: chainHash, Block: hash, BlueScore: chain.BlueScore, DAAScore: chain.DAAScore,
			Time: chain.Time, Fee: merged.TransactionAcceptance[i].Fee,
		}
		for _, entry := range merged.TransactionAcceptance[i].InputUTXOEntries {
			acceptance.Inputs = append(acceptance.Inputs, coinOf(entry))
		}
		if err := w.accept(id, transaction, acceptance, stats); err != nil {
			return errors.Wrapf(err, "transaction %s", id)
		}
	}

	data, err := block.encode()
	if err != nil {
		return err
	}
	if err := w.set(key(keyBlock, hash[:]), data); err != nil {
		return err
	}
	if err := w.set(scoreKey(keyBlueScore, header.BlueScore(), hash), nil); err != nil {
		return err
	}
	for _, parent := range header.DirectParents() {
		parentHash := hashOf(parent)
		if err := w.set(key(keyChild, parentHash[:], hash[:]), nil); err != nil {
			return err
		}
	}
	merge := &MergeRecord{ChainBlock: chainHash, ChainBlockBlueScore: chain.BlueScore, IsRed: merged.IsRed}
	return w.set(key(keyMerge, hash[:]), merge.encode())
}

func coinOf(entry *appmessage.UTXOEntry) Coin {
	if entry == nil {
		return Coin{}
	}
	return Coin{
		Amount: entry.Amount, Script: entry.ScriptPublicKey, DAAScore: entry.BlockDAAScore, IsCoinbase: entry.IsCoinbase,
	}
}

func (w *writer) countBlock(stats *HourStats, isRed bool, blockDifficulty float64, by int64) {
	stats.Blocks += uint64(by)
	stats.DifficultySum += uint64(by * int64(blockDifficulty))
	w.state.Blocks += uint64(by)
	if isRed {
		stats.RedBlocks += uint64(by)
	}
}

func isCoinbase(transaction *externalapi.DomainTransaction) bool {
	return transaction.SubnetworkID.Equal(&subnetworks.SubnetworkIDCoinbase)
}

func (w *writer) countTransaction(transaction *externalapi.DomainTransaction, fee uint64, stats *HourStats, by int64) {
	stats.Transactions += uint64(by)
	w.state.Transactions += uint64(by)
	if isCoinbase(transaction) {
		return
	}
	stats.Payments += uint64(by)
	w.state.Payments += uint64(by)
	stats.Fees += uint64(by * int64(fee))
	w.state.Fees += uint64(by * int64(fee))
}

// accept moves the coins of an accepted transaction.
func (w *writer) accept(id Hash, transaction *externalapi.DomainTransaction, acceptance *Acceptance, stats *HourStats) error {
	if len(acceptance.Inputs) != len(transaction.Inputs) {
		return errors.Wrapf(errInconsistent, "%d inputs spend %d coins", len(transaction.Inputs), len(acceptance.Inputs))
	}
	var moved flows
	for i, input := range transaction.Inputs {
		coin := &acceptance.Inputs[i]
		spent := outpointOf(txIDOf(&input.PreviousOutpoint.TransactionID), input.PreviousOutpoint.Index)
		if err := w.set(key(keySpender, spent[:]), id[:]); err != nil {
			return err
		}
		if coin.Script == nil {
			continue
		}
		address, script, err := w.address(coin.Script)
		if err != nil {
			return err
		}
		if err := w.removeCoin(script, address, spent, coin.Amount); err != nil {
			return err
		}
		moved.of(script, address).sent += coin.Amount
	}
	for i, output := range transaction.Outputs {
		address, script, err := w.address(output.ScriptPublicKey)
		if err != nil {
			return err
		}
		coin := &Coin{Amount: output.Value, DAAScore: acceptance.DAAScore, IsCoinbase: isCoinbase(transaction)}
		if err := w.addCoin(script, address, outpointOf(id, uint32(i)), coin); err != nil {
			return err
		}
		moved.of(script, address).received += output.Value
	}
	for _, f := range moved {
		f.address.Transactions++
		f.address.Received += f.received
		f.address.Sent += f.sent
		entry := &HistoryEntry{Time: acceptance.Time, Received: f.received, Sent: f.sent}
		if err := w.set(historyKey(f.id, acceptance.BlueScore, id), entry.encodeValue()); err != nil {
			return err
		}
	}
	w.countTransaction(transaction, acceptance.Fee, stats, 1)
	if err := w.set(latestKey(keyLatest, acceptance.BlueScore, id), nil); err != nil {
		return err
	}
	if !isCoinbase(transaction) {
		if err := w.set(latestKey(keyPayment, acceptance.BlueScore, id), nil); err != nil {
			return err
		}
	}
	if err := w.storeAccepted(id, transaction, acceptance.Inputs); err != nil {
		return err
	}
	return w.set(transactionKey(id, partAcceptance), acceptance.encode())
}

func (w *writer) storeAccepted(id Hash, transaction *externalapi.DomainTransaction, coins []Coin) error {
	if len(transaction.Inputs) > 0 {
		w.accepted[id] = struct{}{}
	}
	if w.store.keepSignatures {
		return w.storeBody(id, &signedTransaction{DomainTransaction: transaction})
	}
	return w.storeBody(id, omitSignatures(transaction, coins))
}

// storeUnaccepted stores a transaction whole, since only the acceptance tells which coins it spends. Parallel blocks
// often have the same transactions; one that is accepted from another block is stored already.
func (w *writer) storeUnaccepted(id Hash, transaction *externalapi.DomainTransaction) error {
	if len(transaction.Inputs) > 0 {
		if _, ok := w.accepted[id]; ok {
			return nil
		}
		acceptance, err := w.view.get(transactionKey(id, partAcceptance))
		if err != nil || acceptance != nil {
			return err
		}
	}
	return w.storeBody(id, &signedTransaction{DomainTransaction: transaction})
}

func (w *writer) storeBody(id Hash, transaction *signedTransaction) error {
	body, err := transaction.encode()
	if err != nil {
		return err
	}
	return w.set(transactionKey(id, partBody), body)
}

// undo takes the last chain block off the chain again. Its blocks and transactions stay known, as they are still in
// the DAG, but are not merged or accepted by it any more. It reads what it undoes from the database, so one writer
// undoes one block and nothing else.
func (w *writer) undo(hash Hash) error {
	if w.state.Cursor != hash.String() {
		return errors.Wrapf(errInconsistent, "chain block %s left the chain, but the last one here is %s", hash, w.state.Cursor)
	}
	record, err := w.view.ChainBlock(w.state.CursorBlueScore, hash)
	if err != nil {
		return err
	}
	if record == nil {
		// The first block of the index: nothing is known about what it did.
		return errors.Wrapf(errInconsistent, "chain block %s cannot be undone", hash)
	}
	if err := w.enterDay(record.Time); err != nil {
		return err
	}
	stats, err := w.hour(record.Time)
	if err != nil {
		return err
	}

	for i := len(record.Merged) - 1; i >= 0; i-- {
		merged := record.Merged[i]
		block, err := w.view.Block(merged.Hash)
		if err != nil {
			return err
		}
		if block == nil {
			return errors.Wrapf(errInconsistent, "merged block %s is missing", merged.Hash)
		}
		for j := len(block.TransactionIDs) - 1; j >= 0; j-- {
			if err := w.unaccept(block.TransactionIDs[j], hash, merged.Hash, stats); err != nil {
				return errors.Wrapf(err, "transaction %s", block.TransactionIDs[j])
			}
		}
		w.countBlock(stats, merged.IsRed, difficultyOf(w.powMax, block.Header.Bits()), -1)
		if err := w.delete(key(keyMerge, merged.Hash[:])); err != nil {
			return err
		}
	}
	stats.ChainBlocks--
	stats.Supply = w.state.Supply
	if err := w.delete(scoreKey(keyChain, record.BlueScore, hash)); err != nil {
		return err
	}

	// The parent is the selected parent, which this block merged, so its record is there.
	parent, err := w.view.Block(record.Parent)
	if err != nil {
		return err
	}
	if parent == nil {
		return errors.Wrapf(errInconsistent, "chain block %s is missing", record.Parent)
	}
	w.state.Cursor, w.state.CursorTime = record.Parent.String(), parent.Header.TimeInMilliseconds()
	w.state.CursorBlueScore, w.state.CursorDAAScore = parent.Header.BlueScore(), parent.Header.DAAScore()
	return nil
}

// unaccept leaves the transaction's body as it is, so signatures that were left out when it was accepted stay out. They
// come back if another block with the transaction is merged and does not get it accepted.
func (w *writer) unaccept(id, chainHash, blockHash Hash, stats *HourStats) error {
	transaction, err := w.view.Transaction(id)
	if err != nil {
		return err
	}
	if transaction == nil {
		return errors.Wrap(errInconsistent, "it is missing")
	}
	acceptance := transaction.Acceptance
	// The same transaction may be in several merged blocks and is accepted from one of them.
	if acceptance == nil || acceptance.AcceptingBlock != chainHash || acceptance.Block != blockHash {
		return nil
	}
	var moved flows
	for i, output := range transaction.Body.Outputs {
		address, script, err := w.address(output.ScriptPublicKey)
		if err != nil {
			return err
		}
		if err := w.removeCoin(script, address, outpointOf(id, uint32(i)), output.Value); err != nil {
			return err
		}
		moved.of(script, address).received += output.Value
	}
	for i, input := range transaction.Body.Inputs {
		coin := &acceptance.Inputs[i]
		spent := outpointOf(txIDOf(&input.PreviousOutpoint.TransactionID), input.PreviousOutpoint.Index)
		if err := w.delete(key(keySpender, spent[:])); err != nil {
			return err
		}
		if coin.Script == nil {
			continue
		}
		address, script, err := w.address(coin.Script)
		if err != nil {
			return err
		}
		if err := w.addCoin(script, address, spent, coin); err != nil {
			return err
		}
		moved.of(script, address).sent += coin.Amount
	}
	for _, f := range moved {
		f.address.Transactions--
		f.address.Received -= f.received
		f.address.Sent -= f.sent
		if err := w.delete(historyKey(f.id, acceptance.BlueScore, id)); err != nil {
			return err
		}
	}
	w.countTransaction(transaction.Body.DomainTransaction, acceptance.Fee, stats, -1)
	if err := w.delete(latestKey(keyLatest, acceptance.BlueScore, id)); err != nil {
		return err
	}
	if !isCoinbase(transaction.Body.DomainTransaction) {
		if err := w.delete(latestKey(keyPayment, acceptance.BlueScore, id)); err != nil {
			return err
		}
	}
	return w.delete(transactionKey(id, partAcceptance))
}

// resetBalances empties the coins and balances, so that they can be read again from another pruning point.
func (w *writer) resetBalances() error {
	zero := make(encoder, 0, 1)
	zero.uint(0)
	for _, prefix := range []byte{keyCoin, keyRich} {
		if err := w.batch.DeleteRange([]byte{prefix}, []byte{prefix + 1}, nil); err != nil {
			return errors.WithStack(err)
		}
	}
	w.state.Supply = 0
	return w.view.scanPrefix([]byte{keyAddress}, false, func(k, value []byte) (bool, error) {
		address, err := decodeAddressRecord(value)
		if err != nil {
			return false, err
		}
		if address.Balance == 0 && address.Coins == 0 {
			return true, nil
		}
		address.Balance, address.Coins = 0, 0
		if err := w.set(key(keyDayBalance, k[1:], be32(w.day)), zero); err != nil {
			return false, err
		}
		// Written here and not through w.addresses: there can be millions of them.
		return true, w.set(append([]byte(nil), k...), address.encode())
	})
}
