package main

import (
	"context"
	"encoding/binary"
	"fmt"
	"math/big"
	"strings"
	"sync"
	"sync/atomic"
	"unicode"

	"github.com/QuantumDAG/QDAG/v2/domain/consensus/model/externalapi"
	"github.com/QuantumDAG/QDAG/v2/domain/consensus/utils/blockheader"
	"github.com/QuantumDAG/QDAG/v2/domain/consensus/utils/consensushashing"
	"github.com/QuantumDAG/QDAG/v2/domain/consensus/utils/merkle"
	"github.com/QuantumDAG/QDAG/v2/domain/consensus/utils/muhash"
	"github.com/QuantumDAG/QDAG/v2/domain/consensus/utils/pow"
	"github.com/QuantumDAG/QDAG/v2/domain/consensus/utils/subnetworks"
	"github.com/QuantumDAG/QDAG/v2/domain/consensus/utils/transactionhelper"
)

// genesisSpec is what the user chooses about a genesis block. Everything else in the block is fixed:
// version 0, no parents, a zero accepted-ID merkle root, the empty MuHash as UTXO commitment, zero DAA
// score, blue score and blue work, and a zero pruning point.
type genesisSpec struct {
	ExtraData     []byte // appended to the coinbase payload after the script
	TimeInMillis  int64
	Bits          uint32
	Subsidy       uint64
	VarPrefix     string // "" for mainnet's genesisX names, "testnet" for testnetGenesisX, ...
	ExtraDataText string // the message as typed, for the comment in the generated code; empty for raw hex
}

// genesisPayload builds the genesis coinbase payload. Genesis coinbases predate the 8-byte entropy
// field, so the prefix is the blue score and the subsidy only (coinbasemanager's
// genesisPrefixLength), followed by script version 0, a one-byte script OP_FALSE, and the extra data.
func genesisPayload(subsidy uint64, extraData []byte) []byte {
	payload := make([]byte, 0, 8+8+2+1+1+len(extraData))
	payload = binary.LittleEndian.AppendUint64(payload, 0) // blue score
	payload = binary.LittleEndian.AppendUint64(payload, subsidy)
	payload = binary.LittleEndian.AppendUint16(payload, 0) // script version
	payload = append(payload, 0x01)                        // script length
	payload = append(payload, 0x00)                        // OP_FALSE
	return append(payload, extraData...)
}

func genesisCoinbase(spec *genesisSpec) *externalapi.DomainTransaction {
	return transactionhelper.NewSubnetworkTransaction(0, []*externalapi.DomainTransactionInput{},
		[]*externalapi.DomainTransactionOutput{}, &subnetworks.SubnetworkIDCoinbase, 0,
		genesisPayload(spec.Subsidy, spec.ExtraData))
}

func genesisHeader(merkleRoot *externalapi.DomainHash, timeInMillis int64, bits uint32, nonce uint64) externalapi.BlockHeader {
	return blockheader.NewImmutableBlockHeader(
		0,
		[]externalapi.BlockLevelParents{},
		merkleRoot,
		&externalapi.DomainHash{},
		externalapi.NewDomainHashFromByteArray(muhash.EmptyMuHashHash.AsArray()),
		timeInMillis,
		bits,
		nonce,
		0,
		0,
		big.NewInt(0),
		&externalapi.DomainHash{},
	)
}

// buildGenesis builds the genesis block of spec with the given nonce.
func buildGenesis(spec *genesisSpec, nonce uint64) *externalapi.DomainBlock {
	coinbase := genesisCoinbase(spec)
	transactions := []*externalapi.DomainTransaction{coinbase}
	merkleRoot := merkle.CalculateHashMerkleRoot(transactions)
	return &externalapi.DomainBlock{
		Header:       genesisHeader(merkleRoot, spec.TimeInMillis, spec.Bits, nonce),
		Transactions: transactions,
	}
}

// mineResult is a nonce whose HoohashV2 proof-of-work value is at or below the target of the header's
// bits.
type mineResult struct {
	Nonce    uint64
	PowValue *big.Int
	PowHash  *externalapi.DomainHash
}

// mine searches nonces from startNonce upward on threads goroutines, worker i trying
// startNonce+i, startNonce+i+threads, ... It returns the first nonce any worker finds, or ctx's error.
// hashes counts every evaluated nonce, for progress reports.
func mine(parent context.Context, header externalapi.BlockHeader, startNonce uint64, threads int, hashes *atomic.Uint64) (*mineResult, error) {
	ctx, cancel := context.WithCancel(parent)
	defer cancel()

	found := make(chan *mineResult, threads)
	var wg sync.WaitGroup
	for i := range threads {
		wg.Go(func() {
			// The pre-PoW hash and the matrix ignore the time and the nonce, so each worker builds its
			// state once and then only moves the nonce.
			state := pow.NewState(header.ToMutable())
			state.Nonce = startNonce + uint64(i)
			for batch := 0; ; batch++ {
				if batch%256 == 0 && ctx.Err() != nil {
					return
				}
				powValue, powHash := state.CalculateProofOfWorkValue()
				hashes.Add(1)
				if powValue.Cmp(&state.Target) <= 0 {
					found <- &mineResult{Nonce: state.Nonce, PowValue: powValue, PowHash: powHash}
					cancel()
					return
				}
				next := state.Nonce + uint64(threads)
				if next < state.Nonce {
					return // this worker's share of the nonce space is exhausted
				}
				state.Nonce = next
			}
		})
	}
	wg.Wait()

	select {
	case result := <-found:
		return result, nil
	default:
		if err := parent.Err(); err != nil {
			return nil, err
		}
		return nil, fmt.Errorf("the nonce space is exhausted; change the timestamp or the message and try again")
	}
}

// formatGo renders the genesis block as Go declarations in the style of domain/dagconfig/genesis.go.
func formatGo(spec *genesisSpec, block *externalapi.DomainBlock) string {
	name := func(suffix string) string {
		if spec.VarPrefix == "" {
			return "genesis" + suffix
		}
		return spec.VarPrefix + "Genesis" + suffix
	}
	header := block.Header
	coinbase := block.Transactions[0]
	hash := consensushashing.BlockHash(block)

	var b strings.Builder
	fmt.Fprintf(&b, "var %s = []*externalapi.DomainTransactionOutput{}\n\n", name("TxOuts"))
	fmt.Fprintf(&b, "var %s = []byte{\n", name("TxPayload"))
	p := coinbase.Payload
	fmt.Fprintf(&b, "\t%s // Blue score\n", hexBytes(p[0:8]))
	fmt.Fprintf(&b, "\t%s // Subsidy\n", hexBytes(p[8:16]))
	fmt.Fprintf(&b, "\t%s // Script version\n", hexBytes(p[16:18]))
	fmt.Fprintf(&b, "\t%s // Varint\n", hexBytes(p[18:19]))
	fmt.Fprintf(&b, "\t%s // OP-FALSE\n", hexBytes(p[19:20]))
	if comment := commentText(spec.ExtraDataText); comment != "" {
		fmt.Fprintf(&b, "\t// %s\n", comment)
	}
	writeHexRows(&b, p[20:])
	b.WriteString("}\n\n")

	fmt.Fprintf(&b, "var %s = transactionhelper.NewSubnetworkTransaction(0,\n", name("CoinbaseTx"))
	fmt.Fprintf(&b, "\t[]*externalapi.DomainTransactionInput{}, %s,\n", name("TxOuts"))
	fmt.Fprintf(&b, "\t&subnetworks.SubnetworkIDCoinbase, 0, %s)\n\n", name("TxPayload"))

	fmt.Fprintf(&b, "// %s is %s.\n", name("Hash"), hash)
	fmt.Fprintf(&b, "var %s = externalapi.NewDomainHashFromByteArray(&[externalapi.DomainHashSize]byte{\n", name("Hash"))
	writeHexRows(&b, hash.ByteSlice())
	b.WriteString("})\n\n")

	fmt.Fprintf(&b, "// %s is %s.\n", name("MerkleRoot"), header.HashMerkleRoot())
	fmt.Fprintf(&b, "var %s = externalapi.NewDomainHashFromByteArray(&[externalapi.DomainHashSize]byte{\n", name("MerkleRoot"))
	writeHexRows(&b, header.HashMerkleRoot().ByteSlice())
	b.WriteString("})\n\n")

	fmt.Fprintf(&b, "var %s = externalapi.DomainBlock{\n", name("Block"))
	b.WriteString("\tHeader: blockheader.NewImmutableBlockHeader(\n")
	b.WriteString("\t\t0,\n")
	b.WriteString("\t\t[]externalapi.BlockLevelParents{},\n")
	fmt.Fprintf(&b, "\t\t%s,\n", name("MerkleRoot"))
	b.WriteString("\t\t&externalapi.DomainHash{},\n")
	b.WriteString("\t\texternalapi.NewDomainHashFromByteArray(muhash.EmptyMuHashHash.AsArray()),\n")
	fmt.Fprintf(&b, "\t\t%d,\n", header.TimeInMilliseconds())
	fmt.Fprintf(&b, "\t\t0x%08x,\n", header.Bits())
	fmt.Fprintf(&b, "\t\t%d,\n", header.Nonce())
	b.WriteString("\t\t0,\n")
	b.WriteString("\t\t0,\n")
	b.WriteString("\t\tbig.NewInt(0),\n")
	b.WriteString("\t\t&externalapi.DomainHash{},\n")
	b.WriteString("\t),\n")
	fmt.Fprintf(&b, "\tTransactions: []*externalapi.DomainTransaction{%s},\n", name("CoinbaseTx"))
	b.WriteString("}\n")
	return b.String()
}

func hexBytes(bs []byte) string {
	parts := make([]string, len(bs))
	for i, x := range bs {
		parts[i] = fmt.Sprintf("0x%02x,", x)
	}
	return strings.Join(parts, " ")
}

func writeHexRows(b *strings.Builder, bs []byte) {
	for len(bs) > 0 {
		n := min(8, len(bs))
		fmt.Fprintf(b, "\t%s\n", hexBytes(bs[:n]))
		bs = bs[n:]
	}
}

// commentText returns text for a one-line Go comment, or "" when text has characters that would not
// read well there.
func commentText(text string) string {
	if text == "" {
		return ""
	}
	for _, r := range text {
		if !unicode.IsPrint(r) {
			return ""
		}
	}
	return text
}
