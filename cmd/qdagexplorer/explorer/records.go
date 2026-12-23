package explorer

import (
	"encoding/binary"
	"encoding/hex"

	"github.com/QuantumDAG/QDAG/v2/domain/consensus/database/serialization"
	"github.com/QuantumDAG/QDAG/v2/domain/consensus/model/externalapi"
	"github.com/pkg/errors"
	"golang.org/x/crypto/blake2b"
	"google.golang.org/protobuf/proto"
)

// Hash is a block hash or a transaction ID.
type Hash [32]byte

func (h Hash) String() string { return hex.EncodeToString(h[:]) }

// ParseHash parses 64 hex digits.
func ParseHash(s string) (Hash, error) {
	var h Hash
	if len(s) != 64 {
		return h, errors.Errorf("%q is not 64 hex digits", s)
	}
	_, err := hex.Decode(h[:], []byte(s))
	return h, errors.WithStack(err)
}

func hashOf(hash *externalapi.DomainHash) Hash {
	if hash == nil {
		return Hash{}
	}
	return Hash(*hash.ByteArray())
}

func txIDOf(id *externalapi.DomainTransactionID) Hash { return Hash(*id.ByteArray()) }

func hashesOf(hashes []*externalapi.DomainHash) []Hash {
	result := make([]Hash, len(hashes))
	for i, hash := range hashes {
		result[i] = hashOf(hash)
	}
	return result
}

// scriptID names whoever a script pays. Scripts have any length, and an address is only known for the standard
// ones, so keys hold this hash of the script instead.
type scriptID [20]byte

func scriptIDOf(script *externalapi.ScriptPublicKey) scriptID {
	hasher, err := blake2b.New(len(scriptID{}), nil)
	if err != nil {
		panic(err) // Only for a bad size
	}
	hasher.Write([]byte{byte(script.Version >> 8), byte(script.Version)})
	hasher.Write(script.Script)
	return scriptID(hasher.Sum(nil))
}

// The records are little-endian varints and length-prefixed bytes, in the order the encode functions write them.

type encoder []byte

func (e *encoder) uint(v uint64)   { *e = binary.AppendUvarint(*e, v) }
func (e *encoder) hash(h Hash)     { *e = append(*e, h[:]...) }
func (e *encoder) bytes(b []byte)  { e.uint(uint64(len(b))); *e = append(*e, b...) }
func (e *encoder) hashes(h []Hash) { e.uint(uint64(len(h))); e.rawHashes(h) }

func (e *encoder) rawHashes(hashes []Hash) {
	for _, h := range hashes {
		e.hash(h)
	}
}

func (e *encoder) bool(b bool) {
	if b {
		*e = append(*e, 1)
	} else {
		*e = append(*e, 0)
	}
}

func (e *encoder) script(s *externalapi.ScriptPublicKey) {
	e.uint(uint64(s.Version))
	e.bytes(s.Script)
}

// decoder reads what encoder wrote. After the first mistake every read returns zero and err stays set.
type decoder struct {
	data []byte
	err  error
}

func (d *decoder) fail() {
	d.err = errors.New("the record is cut short")
	d.data = nil
}

func (d *decoder) uint() uint64 {
	v, n := binary.Uvarint(d.data)
	if n <= 0 {
		d.fail()
		return 0
	}
	d.data = d.data[n:]
	return v
}

func (d *decoder) take(n int) []byte {
	if n < 0 || n > len(d.data) {
		d.fail()
		return nil
	}
	b := d.data[:n]
	d.data = d.data[n:]
	return b
}

func (d *decoder) hash() Hash {
	var h Hash
	copy(h[:], d.take(len(h)))
	return h
}

func (d *decoder) bytes() []byte { return append([]byte(nil), d.take(int(d.uint()))...) }

func (d *decoder) hashes() []Hash {
	n := d.uint()
	if n > uint64(len(d.data)/len(Hash{})) {
		d.fail()
		return nil
	}
	hashes := make([]Hash, n)
	for i := range hashes {
		hashes[i] = d.hash()
	}
	return hashes
}

func (d *decoder) bool() bool {
	b := d.take(1)
	return len(b) == 1 && b[0] != 0
}

func (d *decoder) script() *externalapi.ScriptPublicKey {
	return &externalapi.ScriptPublicKey{Version: uint16(d.uint()), Script: d.bytes()}
}

// BlockRecord is a block without its transactions.
type BlockRecord struct {
	Header         externalapi.BlockHeader
	SelectedParent Hash // zero for genesis
	MergeSetBlues  []Hash
	MergeSetReds   []Hash
	TransactionIDs []Hash
}

func (r *BlockRecord) encode() ([]byte, error) {
	header, err := proto.Marshal(serialization.DomainBlockHeaderToDbBlockHeader(r.Header))
	if err != nil {
		return nil, errors.WithStack(err)
	}
	e := make(encoder, 0, len(header)+32*(4+len(r.MergeSetBlues)+len(r.MergeSetReds)+len(r.TransactionIDs)))
	e.bytes(header)
	e.hash(r.SelectedParent)
	e.hashes(r.MergeSetBlues)
	e.hashes(r.MergeSetReds)
	e.hashes(r.TransactionIDs)
	return e, nil
}

func decodeBlockRecord(data []byte) (*BlockRecord, error) {
	d := decoder{data: data}
	dbHeader := &serialization.DbBlockHeader{}
	if err := proto.Unmarshal(d.take(int(d.uint())), dbHeader); err != nil {
		return nil, errors.WithStack(err)
	}
	r := &BlockRecord{SelectedParent: d.hash(), MergeSetBlues: d.hashes(), MergeSetReds: d.hashes(), TransactionIDs: d.hashes()}
	if d.err != nil {
		return nil, d.err
	}
	var err error
	r.Header, err = serialization.DbBlockHeaderToDomainBlockHeader(dbHeader)
	return r, err
}

// ChainRecord is a block of the selected chain: what it merged, enough to undo it when it leaves the chain.
type ChainRecord struct {
	Parent    Hash // the chain block before it
	DAAScore  uint64
	BlueScore uint64
	Time      int64
	Merged    []MergedBlock
}

// MergedBlock is a block that a chain block merged.
type MergedBlock struct {
	Hash  Hash
	IsRed bool
}

func (r *ChainRecord) encode() []byte {
	e := make(encoder, 0, 64+33*len(r.Merged))
	e.hash(r.Parent)
	e.uint(r.DAAScore)
	e.uint(r.BlueScore)
	e.uint(uint64(r.Time))
	e.uint(uint64(len(r.Merged)))
	for _, merged := range r.Merged {
		e.hash(merged.Hash)
		e.bool(merged.IsRed)
	}
	return e
}

func decodeChainRecord(data []byte) (*ChainRecord, error) {
	d := decoder{data: data}
	r := &ChainRecord{Parent: d.hash(), DAAScore: d.uint(), BlueScore: d.uint(), Time: int64(d.uint())}
	n := d.uint()
	if n > uint64(len(d.data)/33) {
		return nil, errors.New("the chain record is cut short")
	}
	r.Merged = make([]MergedBlock, n)
	for i := range r.Merged {
		r.Merged[i] = MergedBlock{Hash: d.hash(), IsRed: d.bool()}
	}
	return r, d.err
}

// MergeRecord tells which chain block merged a block.
type MergeRecord struct {
	ChainBlock          Hash
	ChainBlockBlueScore uint64
	IsRed               bool
}

func (r *MergeRecord) encode() []byte {
	e := make(encoder, 0, 48)
	e.hash(r.ChainBlock)
	e.uint(r.ChainBlockBlueScore)
	e.bool(r.IsRed)
	return e
}

func decodeMergeRecord(data []byte) (*MergeRecord, error) {
	d := decoder{data: data}
	r := &MergeRecord{ChainBlock: d.hash(), ChainBlockBlueScore: d.uint(), IsRed: d.bool()}
	return r, d.err
}

// TransactionBlock is a block that contains a transaction. The same transaction can be in several.
type TransactionBlock struct {
	Hash      Hash
	Time      int64
	BlueScore uint64
}

func (r *TransactionBlock) encodeValue() []byte {
	e := make(encoder, 0, 16)
	e.uint(uint64(r.Time))
	e.uint(r.BlueScore)
	return e
}

// Acceptance is what a chain block that accepted a transaction knew about it.
type Acceptance struct {
	AcceptingBlock Hash
	Block          Hash // the merged block it was accepted from
	BlueScore      uint64
	DAAScore       uint64
	Time           int64
	Fee            uint64
	Inputs         []Coin
}

// Coin is an unspent output, or one a transaction spent. A spent coin without a script is one the node does not know
// either: its chain accepted the transaction although the coin is missing from its UTXO set.
type Coin struct {
	Amount     uint64
	Script     *externalapi.ScriptPublicKey
	DAAScore   uint64
	IsCoinbase bool
}

func (r *Acceptance) encode() []byte {
	e := make(encoder, 0, 96+60*len(r.Inputs))
	e.hash(r.AcceptingBlock)
	e.hash(r.Block)
	e.uint(r.BlueScore)
	e.uint(r.DAAScore)
	e.uint(uint64(r.Time))
	e.uint(r.Fee)
	e.uint(uint64(len(r.Inputs)))
	for _, input := range r.Inputs {
		e.bool(input.Script != nil)
		if input.Script == nil {
			continue
		}
		e.uint(input.Amount)
		e.script(input.Script)
		e.uint(input.DAAScore)
		e.bool(input.IsCoinbase)
	}
	return e
}

func decodeAcceptance(data []byte) (*Acceptance, error) {
	d := decoder{data: data}
	r := &Acceptance{
		AcceptingBlock: d.hash(), Block: d.hash(), BlueScore: d.uint(), DAAScore: d.uint(),
		Time: int64(d.uint()), Fee: d.uint(),
	}
	n := d.uint()
	if n > uint64(len(d.data)) {
		return nil, errors.New("the acceptance record is cut short")
	}
	r.Inputs = make([]Coin, n)
	for i := range r.Inputs {
		if !d.bool() {
			continue
		}
		r.Inputs[i] = Coin{Amount: d.uint(), Script: d.script(), DAAScore: d.uint(), IsCoinbase: d.bool()}
	}
	return r, d.err
}

// AddressRecord is what is known about a script that was ever paid.
type AddressRecord struct {
	Script       *externalapi.ScriptPublicKey
	Balance      uint64
	Coins        uint64
	Transactions uint64
	Received     uint64 // since the history starts, like Sent
	Sent         uint64
}

func (r *AddressRecord) encode() []byte {
	e := make(encoder, 0, 80)
	e.script(r.Script)
	e.uint(r.Balance)
	e.uint(r.Coins)
	e.uint(r.Transactions)
	e.uint(r.Received)
	e.uint(r.Sent)
	return e
}

func decodeAddressRecord(data []byte) (*AddressRecord, error) {
	d := decoder{data: data}
	r := &AddressRecord{
		Script: d.script(), Balance: d.uint(), Coins: d.uint(), Transactions: d.uint(),
		Received: d.uint(), Sent: d.uint(),
	}
	return r, d.err
}

// HistoryEntry is what one accepted transaction did to an address.
type HistoryEntry struct {
	TransactionID Hash
	BlueScore     uint64 // of the accepting block
	Time          int64
	Received      uint64
	Sent          uint64
}

func (r *HistoryEntry) encodeValue() []byte {
	e := make(encoder, 0, 24)
	e.uint(uint64(r.Time))
	e.uint(r.Received)
	e.uint(r.Sent)
	return e
}

// HourStats sums up the chain blocks of one hour.
type HourStats struct {
	Hour          uint32 // hours since 1970
	Blocks        uint64
	RedBlocks     uint64
	ChainBlocks   uint64
	Transactions  uint64 // accepted ones
	Payments      uint64 // of these, the ones that are no coinbases
	Fees          uint64
	DifficultySum uint64 // over Blocks
	Supply        uint64 // at the end of the hour
}

func (r *HourStats) encodeValue() []byte {
	e := make(encoder, 0, 40)
	e.uint(r.Blocks)
	e.uint(r.RedBlocks)
	e.uint(r.ChainBlocks)
	e.uint(r.Transactions)
	e.uint(r.Payments)
	e.uint(r.Fees)
	e.uint(r.DifficultySum)
	e.uint(r.Supply)
	return e
}

func decodeHourStats(hour uint32, data []byte) (*HourStats, error) {
	d := decoder{data: data}
	r := &HourStats{
		Hour: hour, Blocks: d.uint(), RedBlocks: d.uint(), ChainBlocks: d.uint(), Transactions: d.uint(),
		Payments: d.uint(), Fees: d.uint(), DifficultySum: d.uint(), Supply: d.uint(),
	}
	return r, d.err
}

func encodeTransaction(transaction *externalapi.DomainTransaction) ([]byte, error) {
	data, err := proto.Marshal(serialization.DomainTransactionToDbTransaction(transaction))
	return data, errors.WithStack(err)
}

func decodeTransaction(data []byte) (*externalapi.DomainTransaction, error) {
	dbTransaction := &serialization.DbTransaction{}
	if err := proto.Unmarshal(data, dbTransaction); err != nil {
		return nil, errors.WithStack(err)
	}
	return serialization.DbTransactionToDomainTransaction(dbTransaction)
}
