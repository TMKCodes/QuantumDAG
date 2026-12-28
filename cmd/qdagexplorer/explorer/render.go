package explorer

import (
	"encoding/binary"
	"encoding/hex"
	"fmt"
	"slices"
	"strconv"

	"github.com/QuantumDAG/QDAG/v2/domain/consensus/model/externalapi"
	"github.com/QuantumDAG/QDAG/v2/domain/consensus/utils/txscript"
	"github.com/QuantumDAG/QDAG/v2/util"
)

// The JSON of blocks and transactions keeps the names and types of the Python REST server this replaces, so that its
// clients can be pointed here. What it did not have is added next to that.

type blockJSON struct {
	Header       blockHeaderJSON        `json:"header"`
	Transactions []blockTransactionJSON `json:"transactions"`
	VerboseData  blockVerboseJSON       `json:"verboseData"`
	Explorer     *blockExtraJSON        `json:"explorer,omitempty"`
}

type blockHeaderJSON struct {
	Version              uint16             `json:"version"`
	HashMerkleRoot       string             `json:"hashMerkleRoot"`
	AcceptedIDMerkleRoot string             `json:"acceptedIdMerkleRoot"`
	UTXOCommitment       string             `json:"utxoCommitment"`
	Timestamp            int64              `json:"timestamp"`
	Bits                 uint32             `json:"bits"`
	Nonce                string             `json:"nonce"`
	DAAScore             uint64             `json:"daaScore"`
	BlueWork             string             `json:"blueWork"`
	Parents              []parentHashesJSON `json:"parents"`
	BlueScore            uint64             `json:"blueScore"`
	PruningPoint         string             `json:"pruningPoint"`
}

type parentHashesJSON struct {
	ParentHashes []string `json:"parentHashes"`
}

type blockVerboseJSON struct {
	Hash                string   `json:"hash"`
	Difficulty          float64  `json:"difficulty"`
	SelectedParentHash  string   `json:"selectedParentHash"`
	TransactionIDs      []string `json:"transactionIds"`
	BlueScore           uint64   `json:"blueScore"`
	ChildrenHashes      []string `json:"childrenHashes"`
	MergeSetBluesHashes []string `json:"mergeSetBluesHashes"`
	MergeSetRedsHashes  []string `json:"mergeSetRedsHashes"`
	IsChainBlock        bool     `json:"isChainBlock"`
}

// blockExtraJSON is what the index knows about a block beyond the node's answer.
type blockExtraJSON struct {
	// MergedBy is the chain block that merged this one, empty until one does.
	MergedBy      string `json:"mergedBy"`
	IsRed         bool   `json:"isRed"`
	Confirmations uint64 `json:"confirmations"`
	MinerAddress  string `json:"minerAddress"`
	MinerData     string `json:"minerData"`
}

type blockTransactionJSON struct {
	Version      uint16                       `json:"version"`
	Inputs       []blockTransactionInputJSON  `json:"inputs"`
	Outputs      []blockTransactionOutputJSON `json:"outputs"`
	LockTime     string                       `json:"lockTime"`
	SubnetworkID string                       `json:"subnetworkId"`
	Gas          string                       `json:"gas"`
	Payload      string                       `json:"payload"`
	VerboseData  blockTransactionVerboseJSON  `json:"verboseData"`
}

type outpointJSON struct {
	TransactionID string `json:"transactionId"`
	Index         uint32 `json:"index"`
}

type blockTransactionInputJSON struct {
	PreviousOutpoint outpointJSON `json:"previousOutpoint"`
	SignatureScript  string       `json:"signatureScript"`
	Sequence         string       `json:"sequence"`
	SigOpCount       byte         `json:"sigOpCount"`
}

type scriptPublicKeyJSON struct {
	Version         uint16 `json:"version"`
	ScriptPublicKey string `json:"scriptPublicKey"`
}

type blockTransactionOutputJSON struct {
	Amount          string              `json:"amount"`
	ScriptPublicKey scriptPublicKeyJSON `json:"scriptPublicKey"`
	VerboseData     outputVerboseJSON   `json:"verboseData"`
}

type outputVerboseJSON struct {
	ScriptPublicKeyType    string `json:"scriptPublicKeyType"`
	ScriptPublicKeyAddress string `json:"scriptPublicKeyAddress"`
}

type blockTransactionVerboseJSON struct {
	TransactionID string `json:"transactionId"`
	Hash          string `json:"hash"`
	Mass          string `json:"mass"`
	BlockHash     string `json:"blockHash"`
	BlockTime     string `json:"blockTime"`
}

// transactionJSON is TxModel of the Python server. A field that was not asked for is left out.
type transactionJSON struct {
	SubnetworkID            string        `json:"subnetwork_id,omitempty"`
	TransactionID           string        `json:"transaction_id,omitempty"`
	Hash                    string        `json:"hash,omitempty"`
	Mass                    string        `json:"mass,omitempty"`
	BlockHash               []string      `json:"block_hash,omitempty"`
	BlockTime               int64         `json:"block_time,omitempty"`
	IsAccepted              *bool         `json:"is_accepted,omitempty"`
	AcceptingBlockHash      string        `json:"accepting_block_hash,omitempty"`
	AcceptingBlockBlueScore *uint64       `json:"accepting_block_blue_score,omitempty"`
	Inputs                  []*inputJSON  `json:"inputs,omitempty"`
	Outputs                 []*outputJSON `json:"outputs,omitempty"`

	// Not in the Python server
	AcceptingBlockTime int64   `json:"accepting_block_time,omitempty"`
	IsCoinbase         *bool   `json:"is_coinbase,omitempty"`
	IsInMempool        *bool   `json:"is_in_mempool,omitempty"`
	Confirmations      *uint64 `json:"confirmations,omitempty"`
	Fee                *uint64 `json:"fee,omitempty"`
	Payload            string  `json:"payload,omitempty"`
}

type inputJSON struct {
	ID                       uint32      `json:"id"`
	TransactionID            string      `json:"transaction_id"`
	Index                    uint32      `json:"index"`
	PreviousOutpointHash     string      `json:"previous_outpoint_hash"`
	PreviousOutpointIndex    uint32      `json:"previous_outpoint_index"`
	PreviousOutpointResolved *outputJSON `json:"previous_outpoint_resolved,omitempty"`
	PreviousOutpointAddress  string      `json:"previous_outpoint_address,omitempty"`
	PreviousOutpointAmount   *uint64     `json:"previous_outpoint_amount,omitempty"`
	SignatureScript          *string     `json:"signature_script,omitempty"`
	SigOpCount               byte        `json:"sig_op_count"`

	// Not in the Python server, and only with the coin the input spends. See signatureTypeOf.
	SignatureType string `json:"signature_type,omitempty"`
	Multisig      string `json:"multisig,omitempty"`
}

type outputJSON struct {
	ID                     uint32 `json:"id"`
	TransactionID          string `json:"transaction_id"`
	Index                  uint32 `json:"index"`
	Amount                 uint64 `json:"amount"`
	ScriptPublicKey        string `json:"script_public_key"`
	ScriptPublicKeyAddress string `json:"script_public_key_address"`
	ScriptPublicKeyType    string `json:"script_public_key_type"`
	AcceptingBlockHash     string `json:"accepting_block_hash,omitempty"`
	// SpentBy is the accepted transaction that spent the output; not in the Python server
	SpentBy string `json:"spent_by,omitempty"`
}

func hexes(hashes []Hash) []string {
	result := make([]string, len(hashes))
	for i, hash := range hashes {
		result[i] = hash.String()
	}
	return result
}

func domainHashStrings(hashes []*externalapi.DomainHash) []string {
	result := make([]string, len(hashes))
	for i, hash := range hashes {
		result[i] = hash.String()
	}
	return result
}

// addressOf returns the address a script pays and the script's type. A script that no address stands for has only
// the type.
func (e *Explorer) addressOf(script *externalapi.ScriptPublicKey) (address, class string) {
	scriptClass, decoded, err := txscript.ExtractScriptPubKeyAddress(script, e.params)
	if err != nil && scriptClass == txscript.NonStandardTy {
		return "", scriptClass.String()
	}
	if decoded == nil {
		return "", scriptClass.String()
	}
	return decoded.EncodeAddress(), scriptClass.String()
}

// parseAddress returns the script an address stands for.
func (e *Explorer) parseAddress(address string) (*externalapi.ScriptPublicKey, error) {
	decoded, err := util.DecodeAddress(address, e.params.Prefix)
	if err != nil {
		return nil, badRequest("%q is not an address of %s: %s", address, e.params.Name, err)
	}
	script, err := txscript.PayToAddrScript(decoded)
	if err != nil {
		return nil, badRequest("%q cannot be paid: %s", address, err)
	}
	return script, nil
}

// coinbasePrefixLengths are the bytes before the miner's script in a coinbase payload: blue score, subsidy and, except
// in a genesis block, entropy.
const (
	genesisCoinbasePrefixLength = 16
	coinbasePrefixLength        = 24
)

// minerOf reads who mined the block out of its coinbase, and what they wrote into it.
func (e *Explorer) minerOf(hash Hash, coinbase *externalapi.DomainTransaction) (address, data string) {
	prefix := coinbasePrefixLength
	if hash.String() == e.params.GenesisHash.String() {
		prefix = genesisCoinbasePrefixLength
	}
	if len(coinbase.Payload) < prefix+3 {
		return "", ""
	}
	payload := coinbase.Payload[prefix:]
	version, length := binary.LittleEndian.Uint16(payload), int(payload[2])
	if len(payload) < 3+length {
		return "", ""
	}
	address, _ = e.addressOf(&externalapi.ScriptPublicKey{Version: version, Script: payload[3 : 3+length]})
	return address, printable(payload[3+length:])
}

// printable returns the text at the start of what a miner wrote: a version, a name or nothing legible at all.
func printable(data []byte) string {
	end := slices.IndexFunc(data, func(b byte) bool { return b < ' ' || b > '~' })
	if end < 0 {
		end = len(data)
	}
	return string(data[:min(end, 200)])
}

func (e *Explorer) renderBlock(hash Hash, record *BlockRecord, transactions []*signedTransaction) *blockJSON {
	header := record.Header
	block := &blockJSON{
		Header: blockHeaderJSON{
			Version:              header.Version(),
			HashMerkleRoot:       header.HashMerkleRoot().String(),
			AcceptedIDMerkleRoot: header.AcceptedIDMerkleRoot().String(),
			UTXOCommitment:       header.UTXOCommitment().String(),
			Timestamp:            header.TimeInMilliseconds(),
			Bits:                 header.Bits(),
			Nonce:                strconv.FormatUint(header.Nonce(), 10),
			DAAScore:             header.DAAScore(),
			BlueWork:             header.BlueWork().Text(16),
			Parents:              make([]parentHashesJSON, len(header.Parents())),
			BlueScore:            header.BlueScore(),
			PruningPoint:         header.PruningPoint().String(),
		},
		VerboseData: blockVerboseJSON{
			Hash:                hash.String(),
			Difficulty:          difficultyOf(e.params.PowMax, header.Bits()),
			TransactionIDs:      hexes(record.TransactionIDs),
			BlueScore:           header.BlueScore(),
			ChildrenHashes:      []string{},
			MergeSetBluesHashes: hexes(record.MergeSetBlues),
			MergeSetRedsHashes:  hexes(record.MergeSetReds),
		},
	}
	if record.SelectedParent != (Hash{}) {
		block.VerboseData.SelectedParentHash = record.SelectedParent.String()
	}
	for i, level := range header.Parents() {
		block.Header.Parents[i].ParentHashes = domainHashStrings(level)
	}
	for i, transaction := range transactions {
		block.Transactions = append(block.Transactions,
			e.renderBlockTransaction(record.TransactionIDs[i], transaction, hash, header.TimeInMilliseconds()))
	}
	return block
}

func (e *Explorer) renderBlockTransaction(id Hash, transaction *signedTransaction, blockHash Hash, blockTime int64) blockTransactionJSON {
	result := blockTransactionJSON{
		Version:      transaction.Version,
		Inputs:       make([]blockTransactionInputJSON, len(transaction.Inputs)),
		Outputs:      make([]blockTransactionOutputJSON, len(transaction.Outputs)),
		LockTime:     strconv.FormatUint(transaction.LockTime, 10),
		SubnetworkID: transaction.SubnetworkID.String(),
		Gas:          strconv.FormatUint(transaction.Gas, 10),
		Payload:      hex.EncodeToString(transaction.Payload),
		VerboseData: blockTransactionVerboseJSON{
			TransactionID: id.String(),
			Hash:          transaction.transactionHash(),
			Mass:          strconv.FormatUint(transaction.mass(e.mass), 10),
			BlockHash:     blockHash.String(),
			BlockTime:     strconv.FormatInt(blockTime, 10),
		},
	}
	for i, input := range transaction.Inputs {
		result.Inputs[i] = blockTransactionInputJSON{
			PreviousOutpoint: outpointJSON{TransactionID: input.PreviousOutpoint.TransactionID.String(), Index: input.PreviousOutpoint.Index},
			SignatureScript:  hex.EncodeToString(input.SignatureScript),
			Sequence:         strconv.FormatUint(input.Sequence, 10),
			SigOpCount:       input.SigOpCount,
		}
	}
	for i, output := range transaction.Outputs {
		address, class := e.addressOf(output.ScriptPublicKey)
		result.Outputs[i] = blockTransactionOutputJSON{
			Amount: strconv.FormatUint(output.Value, 10),
			ScriptPublicKey: scriptPublicKeyJSON{
				Version: output.ScriptPublicKey.Version, ScriptPublicKey: hex.EncodeToString(output.ScriptPublicKey.Script),
			},
			VerboseData: outputVerboseJSON{ScriptPublicKeyType: class, ScriptPublicKeyAddress: address},
		}
	}
	return result
}

// transactionOptions are the parameters of the endpoints that return transactions.
type transactionOptions struct {
	fields           []string // empty for all
	resolve          string   // no, light or full
	signatureScripts bool
	inputs, outputs  bool
	spentBy          bool // look up who spent each output
}

func (o *transactionOptions) wants(field string) bool {
	return len(o.fields) == 0 || slices.Contains(o.fields, field)
}

func (e *Explorer) renderOutput(id Hash, index uint32, output *externalapi.DomainTransactionOutput) *outputJSON {
	address, class := e.addressOf(output.ScriptPublicKey)
	return &outputJSON{
		ID: index, TransactionID: id.String(), Index: index, Amount: output.Value,
		ScriptPublicKey:        hex.EncodeToString(output.ScriptPublicKey.Script),
		ScriptPublicKeyAddress: address, ScriptPublicKeyType: class,
	}
}

// renderTransaction returns a transaction with what became of it. tip is the blue score confirmations count from.
func (e *Explorer) renderTransaction(view *View, transaction *Transaction, tip uint64, options *transactionOptions) (*transactionJSON, error) {
	result := &transactionJSON{}
	body, acceptance := transaction.Body, transaction.Acceptance
	id := transaction.ID.String()
	if options.wants("subnetwork_id") {
		result.SubnetworkID = body.SubnetworkID.String()
	}
	if options.wants("transaction_id") {
		result.TransactionID = id
	}
	if options.wants("hash") {
		result.Hash = body.transactionHash()
	}
	if options.wants("mass") {
		result.Mass = strconv.FormatUint(body.mass(e.mass), 10)
	}
	if options.wants("block_hash") {
		for _, block := range transaction.Blocks {
			result.BlockHash = append(result.BlockHash, block.Hash.String())
		}
	}
	if options.wants("block_time") {
		result.BlockTime = transaction.Time()
	}
	isAccepted := acceptance != nil
	if options.wants("is_accepted") {
		result.IsAccepted = &isAccepted
	}
	if options.wants("is_coinbase") {
		coinbase := isCoinbase(body.DomainTransaction)
		result.IsCoinbase = &coinbase
	}
	if options.wants("payload") {
		result.Payload = hex.EncodeToString(body.Payload)
	}
	if isAccepted {
		if options.wants("accepting_block_hash") {
			result.AcceptingBlockHash = acceptance.AcceptingBlock.String()
		}
		if options.wants("accepting_block_blue_score") {
			result.AcceptingBlockBlueScore = &acceptance.BlueScore
		}
		if options.wants("accepting_block_time") {
			result.AcceptingBlockTime = acceptance.Time
		}
		if options.wants("confirmations") {
			confirmations := tip - min(tip, acceptance.BlueScore) + 1
			result.Confirmations = &confirmations
		}
		if options.wants("fee") {
			result.Fee = &acceptance.Fee
		}
	}

	if options.inputs && options.wants("inputs") {
		for i, input := range body.Inputs {
			rendered := &inputJSON{
				ID: uint32(i), TransactionID: id, Index: uint32(i),
				PreviousOutpointHash:  input.PreviousOutpoint.TransactionID.String(),
				PreviousOutpointIndex: input.PreviousOutpoint.Index,
				SigOpCount:            input.SigOpCount,
			}
			if options.signatureScripts {
				script := hex.EncodeToString(input.SignatureScript)
				rendered.SignatureScript = &script
			}
			if options.resolve != "no" {
				if err := e.resolveInput(view, rendered, input, acceptance, i, options.resolve == "full"); err != nil {
					return nil, err
				}
			}
			result.Inputs = append(result.Inputs, rendered)
		}
	}
	if options.outputs && options.wants("outputs") {
		for i, output := range body.Outputs {
			rendered := e.renderOutput(transaction.ID, uint32(i), output)
			if isAccepted {
				rendered.AcceptingBlockHash = acceptance.AcceptingBlock.String()
				if options.spentBy {
					spender, spent, err := view.Spender(transaction.ID, uint32(i))
					if err != nil {
						return nil, err
					}
					if spent {
						rendered.SpentBy = spender.String()
					}
				}
			}
			result.Outputs = append(result.Outputs, rendered)
		}
	}
	return result, nil
}

// spentOutput returns the coin an input spends, nil for one the explorer does not know. An accepted transaction's coins
// are in its own record, also those from before the index's history.
func (e *Explorer) spentOutput(view *View, input *externalapi.DomainTransactionInput, acceptance *Acceptance, index int) (*externalapi.DomainTransactionOutput, error) {
	if acceptance != nil && index < len(acceptance.Inputs) && acceptance.Inputs[index].Script != nil {
		return &externalapi.DomainTransactionOutput{
			Value: acceptance.Inputs[index].Amount, ScriptPublicKey: acceptance.Inputs[index].Script,
		}, nil
	}
	previousID := txIDOf(&input.PreviousOutpoint.TransactionID)
	output, err := view.Output(previousID, input.PreviousOutpoint.Index)
	if output != nil || err != nil {
		return output, err
	}
	if unmerged := e.tips.transaction(previousID); unmerged != nil && int(input.PreviousOutpoint.Index) < len(unmerged.Body.Outputs) {
		return unmerged.Body.Outputs[input.PreviousOutpoint.Index], nil
	}
	return nil, nil
}

// resolveInput fills in the coin an input spends.
func (e *Explorer) resolveInput(view *View, rendered *inputJSON, input *externalapi.DomainTransactionInput, acceptance *Acceptance, index int, full bool) error {
	output, err := e.spentOutput(view, input, acceptance, index)
	if err != nil {
		return err
	}
	if output == nil {
		return nil
	}
	resolved := e.renderOutput(txIDOf(&input.PreviousOutpoint.TransactionID), input.PreviousOutpoint.Index, output)
	rendered.PreviousOutpointAddress = resolved.ScriptPublicKeyAddress
	rendered.PreviousOutpointAmount = &resolved.Amount
	rendered.SignatureType, rendered.Multisig = signatureTypeOf(output.ScriptPublicKey, input.SignatureScript)
	if full {
		rendered.PreviousOutpointResolved = resolved
	}
	return nil
}

// blockSummaryJSON is a block in a list or in the drawing of the DAG.
type blockSummaryJSON struct {
	Hash           string   `json:"hash"`
	Parents        []string `json:"parents"`
	SelectedParent string   `json:"selectedParent"`
	BlueScore      uint64   `json:"blueScore"`
	DAAScore       uint64   `json:"daaScore"`
	Timestamp      int64    `json:"timestamp"`
	Difficulty     float64  `json:"difficulty"`
	TxCount        int      `json:"txCount"`
	MinerAddress   string   `json:"minerAddress"`
	MinerData      string   `json:"minerData"`
	IsMerged       bool     `json:"isMerged"`
	IsChainBlock   bool     `json:"isChainBlock"`
	IsRed          bool     `json:"isRed"`
}

func (e *Explorer) summarize(hash Hash, record *BlockRecord, coinbase *signedTransaction) *blockSummaryJSON {
	summary := &blockSummaryJSON{
		Hash: hash.String(), Parents: domainHashStrings(record.Header.DirectParents()),
		BlueScore: record.Header.BlueScore(), DAAScore: record.Header.DAAScore(),
		Timestamp: record.Header.TimeInMilliseconds(), Difficulty: difficultyOf(e.params.PowMax, record.Header.Bits()),
		TxCount: len(record.TransactionIDs),
	}
	if record.SelectedParent != (Hash{}) {
		summary.SelectedParent = record.SelectedParent.String()
	}
	if coinbase != nil {
		summary.MinerAddress, summary.MinerData = e.minerOf(hash, coinbase.DomainTransaction)
	}
	return summary
}

// summarizeIndexed is summarize for a block of the index, with its place in the DAG.
func (e *Explorer) summarizeIndexed(view *View, hash Hash) (*blockSummaryJSON, error) {
	record, err := view.Block(hash)
	if err != nil || record == nil {
		return nil, err
	}
	var coinbase *signedTransaction
	if len(record.TransactionIDs) > 0 {
		coinbase, err = lookup(view, transactionKey(record.TransactionIDs[0], partBody), decodeTransaction)
		if err != nil {
			return nil, err
		}
	}
	summary := e.summarize(hash, record, coinbase)
	merge, err := view.Merge(hash)
	if err != nil {
		return nil, err
	}
	summary.IsMerged = merge != nil
	summary.IsRed = merge != nil && merge.IsRed
	chain, err := view.ChainBlock(record.Header.BlueScore(), hash)
	summary.IsChainBlock = chain != nil
	return summary, err
}

func badRequest(format string, args ...any) error {
	return &apiError{status: 400, message: fmt.Sprintf(format, args...)}
}
