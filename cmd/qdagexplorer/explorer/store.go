package explorer

import (
	"encoding/binary"
	"encoding/json"

	"github.com/QuantumDAG/QDAG/v2/domain/consensus/model/externalapi"
	"github.com/cockroachdb/pebble/v2"
	"github.com/cockroachdb/pebble/v2/bloom"
	"github.com/cockroachdb/pebble/v2/sstable"
	"github.com/cockroachdb/pebble/v2/sstable/block"
	"github.com/cockroachdb/pebble/v2/vfs"
	"github.com/pkg/errors"
)

// schemaVersion changes when the records change. An index of another version is not read; it has to be made again.
const schemaVersion = 3

// upgradableSchema is the version that upgrade can turn into this one. It has every signature script.
const upgradableSchema = 2

// The first byte of every key. Numbers in keys are big-endian so that keys sort by them; "~" is the complement,
// which sorts the newest first.
const (
	keyState       = 's' // -> State
	keyBlock       = 'b' // hash -> BlockRecord
	keyMerge       = 'g' // hash -> MergeRecord
	keyChild       = 'x' // parent hash, child hash
	keyBlueScore   = 'n' // blue score, hash
	keyChain       = 'c' // blue score, hash -> ChainRecord
	keyTransaction = 't' // transaction ID, one of the parts below
	keySpender     = 'o' // outpoint -> ID of the transaction that spent it
	keyAddress     = 'a' // script ID -> AddressRecord
	keyHistory     = 'h' // script ID, ~accepting blue score, transaction ID -> HistoryEntry
	keyCoin        = 'u' // script ID, outpoint -> Coin without its script
	keyRich        = 'r' // ~balance, script ID
	keyDayBalance  = 'y' // script ID, day -> balance at the end of that day
	keyHour        = 'p' // hour -> HourStats
	keyLatest      = 'l' // ~accepting blue score, transaction ID
	keyPayment     = 'm' // the same, without coinbases
)

const (
	partBody       = 0 // -> the transaction
	partBlock      = 1 // block hash -> TransactionBlock
	partAcceptance = 2 // -> Acceptance
)

type outpoint [36]byte

func outpointOf(transactionID Hash, index uint32) outpoint {
	var o outpoint
	copy(o[:], transactionID[:])
	binary.BigEndian.PutUint32(o[32:], index)
	return o
}

func (o outpoint) split() (Hash, uint32) { return Hash(o[:32]), binary.BigEndian.Uint32(o[32:]) }

func key(prefix byte, parts ...[]byte) []byte {
	k := make([]byte, 1, 80)
	k[0] = prefix
	for _, part := range parts {
		k = append(k, part...)
	}
	return k
}

func be64(v uint64) []byte { return binary.BigEndian.AppendUint64(nil, v) }
func be32(v uint32) []byte { return binary.BigEndian.AppendUint32(nil, v) }

func scoreKey(prefix byte, blueScore uint64, hash Hash) []byte {
	return key(prefix, be64(blueScore), hash[:])
}

func transactionKey(id Hash, part byte) []byte { return key(keyTransaction, id[:], []byte{part}) }

func historyKey(id scriptID, blueScore uint64, transactionID Hash) []byte {
	return key(keyHistory, id[:], be64(^blueScore), transactionID[:])
}

// latestKey is where a transaction is in the list of all (keyLatest), or of those that are no coinbases (keyPayment).
func latestKey(list byte, blueScore uint64, transactionID Hash) []byte {
	return key(list, be64(^blueScore), transactionID[:])
}

func richKey(balance uint64, id scriptID) []byte { return key(keyRich, be64(^balance), id[:]) }

// State is where the index stands. It is written in the same batch as what it describes.
type State struct {
	Schema  int
	Network string
	Genesis string

	// Cursor is the last chain block that was applied.
	Cursor          string
	CursorBlueScore uint64
	CursorDAAScore  uint64
	CursorTime      int64

	// Importing is set while the balances are read from the node's pruning point. Until it is done they are not whole.
	Importing bool

	// OmittingSignatures is set while the signatures are taken out of an index of the version before.
	OmittingSignatures bool `json:",omitempty"`

	// Gaps are the pieces of history that are missing: before the index was made, and whenever it was off for so
	// long that the node had pruned the blocks it needed.
	Gaps []Gap

	Blocks       uint64
	Transactions uint64 // accepted ones
	Payments     uint64 // of these, the ones that are no coinbases
	Fees         uint64
	Addresses    uint64
	Supply       uint64

	HighestDifficulty *DifficultyRecord
}

// Gap is a piece of history that is missing, between two chain blocks. From is empty for the time before the index.
type Gap struct {
	FromBlock    string `json:"fromBlock"`
	FromTime     int64  `json:"fromTime"`
	FromDAAScore uint64 `json:"fromDaaScore"`
	ToBlock      string `json:"toBlock"`
	ToTime       int64  `json:"toTime"`
	ToDAAScore   uint64 `json:"toDaaScore"`
}

// DifficultyRecord is the block with the highest difficulty so far.
type DifficultyRecord struct {
	Hash       string
	Time       int64
	Difficulty float64
	DAAScore   uint64
	BlueScore  uint64
}

// Store is the explorer's own database.
type Store struct {
	db *pebble.DB
	// keepSignatures stores the signature scripts of ordinary payments too.
	keepSignatures bool
}

// OpenStore opens or makes the database at path. An empty path keeps it in memory, for tests.
func OpenStore(path string, options *pebble.Options) (*Store, error) {
	if options == nil {
		options = &pebble.Options{}
	}
	options.MemTableSize = 64 << 20
	options.MemTableStopWritesThreshold = 4
	options.L0CompactionThreshold = 4
	options.L0StopWritesThreshold = 24
	options.CompactionConcurrencyRange = func() (int, int) { return 1, 3 }
	options.MaxOpenFiles = 2000
	// Most of a record is hashes, which do not get smaller. What does is what is alike in neighbors, and a block of 4 KB
	// has too few of them.
	for i := range options.Levels {
		options.Levels[i].FilterPolicy = bloom.FilterPolicy(10)
		options.Levels[i].FilterType = pebble.TableFilter
		options.Levels[i].BlockSize = 32 << 10
		options.Levels[i].Compression = func() *sstable.CompressionProfile { return block.ZstdCompression }
	}
	db, err := pebble.Open(path, options)
	if err != nil {
		return nil, errors.Wrapf(err, "cannot open the explorer database at %s", path)
	}
	return &Store{db: db}, nil
}

// Close closes the database. Every view has to be closed before.
func (s *Store) Close() error { return s.db.Close() }

// SizeOnDisk returns how many bytes the database takes.
func (s *Store) SizeOnDisk() uint64 { return s.db.Metrics().DiskSpaceUsage() }

// View returns the index as it is now, whatever is written later. It has to be closed.
func (s *Store) View() *View {
	snapshot := s.db.NewSnapshot()
	return &View{reader: snapshot, close: snapshot.Close}
}

// View reads the index.
type View struct {
	reader pebble.Reader
	close  func() error
}

// Close releases the view.
func (v *View) Close() {
	if v.close != nil {
		_ = v.close()
	}
}

// get returns nil for a key that does not exist.
func (v *View) get(k []byte) ([]byte, error) {
	value, closer, err := v.reader.Get(k)
	if errors.Is(err, pebble.ErrNotFound) {
		return nil, nil
	}
	if err != nil {
		return nil, errors.WithStack(err)
	}
	defer closer.Close()
	return append(make([]byte, 0, len(value)+1), value...), nil
}

func lookup[T any](v *View, k []byte, decode func([]byte) (*T, error)) (*T, error) {
	data, err := v.get(k)
	if err != nil || data == nil {
		return nil, err
	}
	record, err := decode(data)
	return record, errors.Wrapf(err, "record %x", k)
}

// prefixEnd is the first key after all keys that start with prefix.
func prefixEnd(prefix []byte) []byte {
	end := append([]byte(nil), prefix...)
	for i := len(end) - 1; i >= 0; i-- {
		end[i]++
		if end[i] != 0 {
			return end[:i+1]
		}
	}
	return nil
}

// scan calls visit with the keys in [lower, upper) and their values until it returns false. The slices are only
// valid during the call.
func (v *View) scan(lower, upper []byte, reverse bool, visit func(k, value []byte) (bool, error)) error {
	iterator, err := v.reader.NewIter(&pebble.IterOptions{LowerBound: lower, UpperBound: upper})
	if err != nil {
		return errors.WithStack(err)
	}
	defer iterator.Close()
	first, next := iterator.First, iterator.Next
	if reverse {
		first, next = iterator.Last, iterator.Prev
	}
	for ok := first(); ok; ok = next() {
		value, err := iterator.ValueAndErr()
		if err != nil {
			return errors.WithStack(err)
		}
		goOn, err := visit(iterator.Key(), value)
		if err != nil || !goOn {
			return err
		}
	}
	return errors.WithStack(iterator.Error())
}

func (v *View) scanPrefix(prefix []byte, reverse bool, visit func(k, value []byte) (bool, error)) error {
	return v.scan(prefix, prefixEnd(prefix), reverse, visit)
}

// State returns nil for a new database.
func (v *View) State() (*State, error) {
	return lookup(v, []byte{keyState}, func(data []byte) (*State, error) {
		state := &State{}
		return state, json.Unmarshal(data, state)
	})
}

// Block returns nil for a block that no chain block merged yet.
func (v *View) Block(hash Hash) (*BlockRecord, error) {
	return lookup(v, key(keyBlock, hash[:]), decodeBlockRecord)
}

// Merge tells which chain block merged the block, or nil.
func (v *View) Merge(hash Hash) (*MergeRecord, error) {
	return lookup(v, key(keyMerge, hash[:]), decodeMergeRecord)
}

// ChainBlock returns nil when the block is not in the selected chain.
func (v *View) ChainBlock(blueScore uint64, hash Hash) (*ChainRecord, error) {
	return lookup(v, scoreKey(keyChain, blueScore, hash), decodeChainRecord)
}

// Children returns the blocks that have the block as a direct parent.
func (v *View) Children(hash Hash) ([]Hash, error) {
	children := []Hash{}
	err := v.scanPrefix(key(keyChild, hash[:]), false, func(k, _ []byte) (bool, error) {
		children = append(children, Hash(k[33:]))
		return true, nil
	})
	return children, err
}

// ScoredHash is a block with its blue score.
type ScoredHash struct {
	Hash      Hash
	BlueScore uint64
}

// BlocksByBlueScore returns up to limit blocks with from <= blue score <= to.
func (v *View) BlocksByBlueScore(from, to uint64, newestFirst bool, limit int) ([]ScoredHash, error) {
	return v.scored(keyBlueScore, from, to, newestFirst, limit)
}

// ChainByBlueScore is BlocksByBlueScore for the blocks of the selected chain.
func (v *View) ChainByBlueScore(from, to uint64, newestFirst bool, limit int) ([]ScoredHash, error) {
	return v.scored(keyChain, from, to, newestFirst, limit)
}

func (v *View) scored(prefix byte, from, to uint64, newestFirst bool, limit int) ([]ScoredHash, error) {
	upper := prefixEnd(key(prefix, be64(to)))
	hashes := []ScoredHash{}
	if limit <= 0 {
		return hashes, nil
	}
	err := v.scan(key(prefix, be64(from)), upper, newestFirst, func(k, _ []byte) (bool, error) {
		hashes = append(hashes, ScoredHash{BlueScore: binary.BigEndian.Uint64(k[1:]), Hash: Hash(k[9:])})
		return len(hashes) < limit, nil
	})
	return hashes, err
}

// Transaction is a transaction and what became of it.
type Transaction struct {
	ID     Hash
	Body   *signedTransaction
	Blocks []TransactionBlock
	// Acceptance is nil for a transaction that no chain block accepted.
	Acceptance *Acceptance
}

// Time is the time of the block the transaction was accepted from, or of its first block.
func (t *Transaction) Time() int64 {
	var earliest int64
	for _, block := range t.Blocks {
		if t.Acceptance != nil && t.Acceptance.Block == block.Hash {
			return block.Time
		}
		if earliest == 0 || block.Time < earliest {
			earliest = block.Time
		}
	}
	return earliest
}

// Transaction returns nil for a transaction that is in no merged block.
func (v *View) Transaction(id Hash) (*Transaction, error) {
	transaction := &Transaction{ID: id}
	err := v.scanPrefix(key(keyTransaction, id[:]), false, func(k, value []byte) (bool, error) {
		var err error
		switch k[33] {
		case partBody:
			transaction.Body, err = decodeTransaction(value)
		case partBlock:
			d := decoder{data: value}
			transaction.Blocks = append(transaction.Blocks,
				TransactionBlock{Hash: Hash(k[34:]), Time: int64(d.uint()), BlueScore: d.uint()})
			err = d.err
		case partAcceptance:
			transaction.Acceptance, err = decodeAcceptance(value)
		}
		return true, errors.Wrapf(err, "transaction %s", id)
	})
	if err != nil || transaction.Body == nil {
		return nil, err
	}
	return transaction, nil
}

// Output returns an output of an indexed transaction, or nil.
func (v *View) Output(id Hash, index uint32) (*externalapi.DomainTransactionOutput, error) {
	body, err := lookup(v, transactionKey(id, partBody), decodeTransaction)
	if err != nil || body == nil || int(index) >= len(body.Outputs) {
		return nil, err
	}
	return body.Outputs[index], nil
}

// Spender returns the ID of the accepted transaction that spent the output, if there is one.
func (v *View) Spender(id Hash, index uint32) (spender Hash, spent bool, err error) {
	o := outpointOf(id, index)
	data, err := v.get(key(keySpender, o[:]))
	if err != nil || len(data) != len(spender) {
		return Hash{}, false, err
	}
	return Hash(data), true, nil
}

func (v *View) address(id scriptID) (*AddressRecord, error) {
	return lookup(v, key(keyAddress, id[:]), decodeAddressRecord)
}

// Address returns nil for a script that was never paid.
func (v *View) Address(script *externalapi.ScriptPublicKey) (*AddressRecord, error) {
	return v.address(scriptIDOf(script))
}

// HistoryCursor is a place in an address's history.
type HistoryCursor struct {
	BlueScore     uint64
	TransactionID Hash
}

// History returns up to limit of the address's accepted transactions, newest first, after skipping offset of them.
// With a cursor it starts after that entry.
func (v *View) History(script *externalapi.ScriptPublicKey, after *HistoryCursor, offset, limit int) ([]HistoryEntry, error) {
	entries := []HistoryEntry{}
	if limit <= 0 {
		return entries, nil
	}
	id := scriptIDOf(script)
	prefix := key(keyHistory, id[:])
	lower := prefix
	if after != nil {
		lower = append(historyKey(id, after.BlueScore, after.TransactionID), 0)
	}
	err := v.scan(lower, prefixEnd(prefix), false, func(k, value []byte) (bool, error) {
		if offset > 0 {
			offset--
			return true, nil
		}
		d := decoder{data: value}
		entries = append(entries, HistoryEntry{
			BlueScore:     ^binary.BigEndian.Uint64(k[21:]),
			TransactionID: Hash(k[29:]),
			Time:          int64(d.uint()), Received: d.uint(), Sent: d.uint(),
		})
		return len(entries) < limit, d.err
	})
	return entries, err
}

// Latest returns up to limit accepted transactions, newest first, after the given one. The list is keyLatest or
// keyPayment.
func (v *View) Latest(list byte, after *HistoryCursor, limit int) ([]HistoryCursor, error) {
	lower := []byte{list}
	if after != nil {
		lower = append(latestKey(list, after.BlueScore, after.TransactionID), 0)
	}
	latest := []HistoryCursor{}
	if limit <= 0 {
		return latest, nil
	}
	err := v.scan(lower, []byte{list + 1}, false, func(k, _ []byte) (bool, error) {
		latest = append(latest, HistoryCursor{BlueScore: ^binary.BigEndian.Uint64(k[1:]), TransactionID: Hash(k[9:])})
		return len(latest) < limit, nil
	})
	return latest, err
}

// OwnedCoin is a coin and where it is.
type OwnedCoin struct {
	Coin
	TransactionID Hash
	Index         uint32
}

// Coins returns up to limit of the script's unspent outputs, after the given one.
func (v *View) Coins(script *externalapi.ScriptPublicKey, after *outpoint, limit int) ([]OwnedCoin, error) {
	id := scriptIDOf(script)
	prefix := key(keyCoin, id[:])
	lower := prefix
	if after != nil {
		lower = append(key(keyCoin, id[:], after[:]), 0)
	}
	coins := []OwnedCoin{}
	if limit <= 0 {
		return coins, nil
	}
	err := v.scan(lower, prefixEnd(prefix), false, func(k, value []byte) (bool, error) {
		d := decoder{data: value}
		transactionID, index := outpoint(k[21:]).split()
		coins = append(coins, OwnedCoin{
			TransactionID: transactionID, Index: index,
			Coin: Coin{Script: script, Amount: d.uint(), DAAScore: d.uint(), IsCoinbase: d.bool()},
		})
		return len(coins) < limit, d.err
	})
	return coins, err
}

// scanRich calls visit with every script that holds coins, the largest balance first.
func (v *View) scanRich(visit func(balance uint64, id scriptID) (bool, error)) error {
	return v.scanPrefix([]byte{keyRich}, false, func(k, _ []byte) (bool, error) {
		return visit(^binary.BigEndian.Uint64(k[1:]), scriptID(k[9:]))
	})
}

// balanceAt returns the balance at the end of a day, counted from 1970.
func (v *View) balanceAt(id scriptID, day uint32) (uint64, error) {
	balance := uint64(0)
	err := v.scan(key(keyDayBalance, id[:]), key(keyDayBalance, id[:], be32(day+1)), true, func(_, value []byte) (bool, error) {
		d := decoder{data: value}
		balance = d.uint()
		return false, d.err
	})
	return balance, err
}

// DayBalance is a balance at the end of a day.
type DayBalance struct {
	Day     uint32
	Balance uint64
}

// BalanceHistory returns the balance at the end of every day on which it changed, oldest first. Day 0 stands for the
// time before the index's history.
func (v *View) BalanceHistory(script *externalapi.ScriptPublicKey, limit int) ([]DayBalance, error) {
	id := scriptIDOf(script)
	days := []DayBalance{}
	err := v.scanPrefix(key(keyDayBalance, id[:]), true, func(k, value []byte) (bool, error) {
		d := decoder{data: value}
		days = append(days, DayBalance{Day: binary.BigEndian.Uint32(k[21:]), Balance: d.uint()})
		return len(days) < limit, d.err
	})
	for i, j := 0, len(days)-1; i < j; i, j = i+1, j-1 {
		days[i], days[j] = days[j], days[i]
	}
	return days, err
}

// Hours returns the statistics of the hours from <= hour <= to, oldest first.
func (v *View) Hours(from, to uint32) ([]*HourStats, error) {
	hours := []*HourStats{}
	err := v.scan(key(keyHour, be32(from)), prefixEnd(key(keyHour, be32(to))), false, func(k, value []byte) (bool, error) {
		hour, err := decodeHourStats(binary.BigEndian.Uint32(k[1:]), value)
		hours = append(hours, hour)
		return true, err
	})
	return hours, err
}

// memoryFS is a file system for a database that is not kept.
func memoryFS() vfs.FS { return vfs.NewMem() }
