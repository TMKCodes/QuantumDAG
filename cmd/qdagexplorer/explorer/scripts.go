package explorer

import (
	"bytes"
	"encoding/hex"
	"encoding/json"
	"slices"
	"strconv"

	"github.com/QuantumDAG/QDAG/v2/app/appmessage"
	"github.com/QuantumDAG/QDAG/v2/domain/consensus/model/externalapi"
	"github.com/QuantumDAG/QDAG/v2/domain/consensus/utils/consensushashing"
	"github.com/QuantumDAG/QDAG/v2/domain/consensus/utils/subnetworks"
	"github.com/QuantumDAG/QDAG/v2/domain/consensus/utils/txscript"
	"github.com/QuantumDAG/QDAG/v2/domain/consensus/utils/utxo"
	"github.com/QuantumDAG/QDAG/v2/infrastructure/network/rpcclient"
	"github.com/pkg/errors"
)

// scriptFlags are the flags consensus runs every script with.
const scriptFlags = txscript.ScriptEnableMLDSA

// A script of a few hundred bytes can copy a few kilobytes back and forth hundreds of times. Past these the run goes
// on, for its result, but its steps are no longer told.
const (
	maxToldSteps = 1000
	maxToldBytes = 256 << 10
)

const (
	scriptValid   = "valid"
	scriptInvalid = "invalid"
	// scriptUnknown is for a run that something is missing for.
	scriptUnknown = "unknown"
	// scriptOutput is for an output script alone that needs what a spender shows. It is no mistake in the script.
	scriptOutput = "output"
)

type scriptAnalysisJSON struct {
	Scripts []*scriptJSON     `json:"scripts"`
	Steps   []*scriptStepJSON `json:"steps"`
	// IsShortened is true when there were more steps than Steps has.
	IsShortened bool             `json:"isShortened"`
	Result      scriptResultJSON `json:"result"`
	Input       *scriptInputJSON `json:"input,omitempty"`
}

type scriptJSON struct {
	// Role is signature for the one of the spender, output for the one of the coins, and redeem for the one whose
	// hash is in the output.
	Role         string             `json:"role"`
	Version      uint16             `json:"version"`
	Type         string             `json:"type,omitempty"`
	Address      string             `json:"address,omitempty"`
	Hex          string             `json:"hex"`
	Instructions []*instructionJSON `json:"instructions"`
	// Problem is why the script cannot be read past its instructions.
	Problem string `json:"problem,omitempty"`
}

type instructionJSON struct {
	Offset  int    `json:"offset"`
	Opcode  string `json:"opcode"`
	Data    string `json:"data,omitempty"`
	Meaning string `json:"meaning"`
	code    byte
}

// scriptStepJSON is one instruction that ran, and the stacks after it: the items at the bottom that it kept, and then
// the new ones, the top one last.
type scriptStepJSON struct {
	Script      int `json:"script"`
	Instruction int `json:"instruction"`
	// IsSkipped is true in a branch that was not taken.
	IsSkipped bool     `json:"isSkipped,omitempty"`
	Kept      int      `json:"kept"`
	Pushed    []string `json:"pushed"`
	AltKept   int      `json:"altKept"`
	AltPushed []string `json:"altPushed"`
}

type scriptResultJSON struct {
	Status string `json:"status"`
	// Code is the engine's name of an error, such as ErrEvalFalse.
	Code    string `json:"code,omitempty"`
	Message string `json:"message,omitempty"`
}

type scriptInputJSON struct {
	TransactionID string `json:"transactionId"`
	Index         int    `json:"index"`
	// Coin is the output the input spends. It is missing when the explorer does not know it.
	Coin       *outputJSON `json:"coin,omitempty"`
	Sequence   string      `json:"sequence"`
	LockTime   string      `json:"lockTime"`
	SigOpCount byte        `json:"sigOpCount"`
	IsAccepted bool        `json:"isAccepted"`
	// CountedSigOps is how many signature checks the scripts have, which SigOpCount has to say. It is missing without
	// both scripts.
	CountedSigOps *int `json:"countedSigOps,omitempty"`
}

func (e *Explorer) renderScript(role string, script *externalapi.ScriptPublicKey) *scriptJSON {
	instructions, err := txscript.Instructions(script.Script)
	result := &scriptJSON{Role: role, Version: script.Version, Hex: hex.EncodeToString(script.Script), Instructions: make([]*instructionJSON, len(instructions))}
	for i := range instructions {
		result.Instructions[i] = &instructionJSON{
			Offset: instructions[i].Offset, Opcode: instructions[i].Name,
			Data: hex.EncodeToString(instructions[i].Data), Meaning: meaningOf(&instructions[i]), code: instructions[i].Opcode,
		}
	}
	if err != nil {
		result.Problem = err.Error()
	}
	if role != "signature" {
		result.Address, result.Type = e.addressOf(script)
	}
	return result
}

// scriptRun runs the scripts of one input and writes down what happens.
type scriptRun struct {
	explorer   *Explorer
	analysis   *scriptAnalysisJSON
	stack, alt [][]byte
	told       int
}

func (r *scriptRun) finish(err error) {
	result := &r.analysis.Result
	if err == nil {
		result.Status = scriptValid
		return
	}
	result.Status, result.Message = scriptInvalid, err.Error()
	var scriptError txscript.Error
	if errors.As(err, &scriptError) {
		result.Code = scriptError.ErrorCode.String()
	}
}

// difference returns how many items both stacks start with, and the others of the stack after.
func (r *scriptRun) difference(before, after [][]byte) (kept int, pushed []string) {
	for kept < len(before) && kept < len(after) && bytes.Equal(before[kept], after[kept]) {
		kept++
	}
	pushed = make([]string, 0, len(after)-kept)
	for _, item := range after[kept:] {
		r.told += len(item)
		if r.told > maxToldBytes {
			r.analysis.IsShortened = true
			return kept, nil
		}
		pushed = append(pushed, hex.EncodeToString(item))
	}
	return kept, pushed
}

func (r *scriptRun) tell(step *scriptStepJSON, stack, alt [][]byte) {
	if len(r.analysis.Steps) >= maxToldSteps {
		r.analysis.IsShortened = true
	}
	if r.analysis.IsShortened {
		return
	}
	step.Kept, step.Pushed = r.difference(r.stack, stack)
	step.AltKept, step.AltPushed = r.difference(r.alt, alt)
	if r.analysis.IsShortened {
		return // Half a step would be a wrong one
	}
	r.stack, r.alt = stack, alt
	r.analysis.Steps = append(r.analysis.Steps, step)
}

// run steps through the scripts of the transaction's input the way consensus does. Without a real transaction it ends
// before the first instruction that looks at one.
func (r *scriptRun) run(output *externalapi.ScriptPublicKey, transaction *externalapi.DomainTransaction, index int, isReal bool) {
	engine, err := txscript.NewEngine(output, transaction, index, scriptFlags, nil, nil, nil, &consensushashing.SighashReusedValues{})
	if err != nil {
		r.finish(err)
		return
	}
	isScriptHash := txscript.IsPayToScriptHash(output)
	for done := false; !done; {
		var step scriptStepJSON
		step.Script, step.Instruction, step.IsSkipped, err = engine.NextInstruction()
		if err != nil {
			r.finish(err)
			return
		}
		instructions := r.analysis.Scripts[step.Script].Instructions
		next := instructions[step.Instruction]
		if !isReal && !step.IsSkipped && transactionOpcodes[next.code] {
			r.analysis.Result = scriptResultJSON{Status: scriptUnknown, Message: next.Opcode + " looks at the transaction that spends the coins, and there is none here."}
			return
		}
		done, err = engine.Step()
		stack := engine.GetStack()
		if err == nil && isScriptHash && step.Script == 0 && step.Instruction == len(instructions)-1 {
			// The last thing the spender shows is the script behind the hash, which runs after the hash was compared
			r.analysis.Scripts = append(r.analysis.Scripts,
				r.explorer.renderScript("redeem", &externalapi.ScriptPublicKey{Version: output.Version, Script: stack[len(stack)-1]}))
		}
		r.tell(&step, stack, engine.GetAltStack())
		if err != nil {
			r.finish(err)
			return
		}
	}
	r.finish(engine.CheckErrorCondition(true))
}

func (e *Explorer) analyzeScripts(signature []byte, output *externalapi.ScriptPublicKey, transaction *externalapi.DomainTransaction, index int, isReal bool) *scriptAnalysisJSON {
	analysis := &scriptAnalysisJSON{Steps: []*scriptStepJSON{}, Scripts: []*scriptJSON{
		e.renderScript("signature", &externalapi.ScriptPublicKey{Script: signature}), e.renderScript("output", output),
	}}
	(&scriptRun{explorer: e, analysis: analysis}).run(output, transaction, index, isReal)
	return analysis
}

// analyzeScript answers for scripts that somebody wrote, without a transaction.
func (e *Explorer) analyzeScript(c *call) (*answer, error) {
	var asked struct {
		SignatureScript string `json:"signatureScript"`
		scriptPublicKeyJSON
	}
	if err := json.NewDecoder(c.Body).Decode(&asked); err != nil {
		return nil, badRequest(`The body has to be {"scriptPublicKey": "...", "signatureScript": "..."}: %s`, err)
	}
	signature, err := parseScript("signatureScript", asked.SignatureScript, txscript.MaxSignatureScriptSize)
	if err != nil {
		return nil, err
	}
	script, err := parseScript("scriptPublicKey", asked.ScriptPublicKey, txscript.MaxScriptSize)
	if err != nil {
		return nil, err
	}
	if len(signature) == 0 && len(script) == 0 {
		return nil, badRequest("There is no script to analyze")
	}
	output := &externalapi.ScriptPublicKey{Version: asked.Version, Script: script}
	transaction := &externalapi.DomainTransaction{
		SubnetworkID: subnetworks.SubnetworkIDNative,
		Inputs:       []*externalapi.DomainTransactionInput{{SignatureScript: signature, UTXOEntry: utxo.NewUTXOEntry(0, output, false, 0)}},
	}
	analysis := e.analyzeScripts(signature, output, transaction, 0, false)
	if len(signature) == 0 && needsSpender(analysis) {
		analysis.Steps, analysis.IsShortened = []*scriptStepJSON{}, false
		analysis.Result = scriptResultJSON{Status: scriptOutput, Message: "It says what is needed to spend the coins. " +
			"To run it, the signature script is needed too, which is in the input that spends them."}
	}
	return &answer{value: analysis}, nil
}

// needsSpender is whether a run without a signature script ended because there was none: the output script wanted an item
// from the empty stack, or it is an ordinary one with the public key in it, which comes to the signature check first.
func needsSpender(analysis *scriptAnalysisJSON) bool {
	switch analysis.Result.Status {
	case scriptInvalid:
		return analysis.Result.Code == txscript.ErrInvalidStackOperation.String()
	case scriptUnknown:
		return analysis.Scripts[1].Address != ""
	}
	return false
}

func parseScript(name, text string, maxSize int) ([]byte, error) {
	script, err := hex.DecodeString(text)
	if err != nil {
		return nil, badRequest("%s has to be hex digits, two for each byte", name)
	}
	if len(script) > maxSize {
		return nil, badRequest("%s has %d bytes, and a script can have %d", name, len(script), maxSize)
	}
	return script, nil
}

func (e *Explorer) getInputScript(c *call) (*answer, error) {
	id, err := c.hash("id")
	if err != nil {
		return nil, err
	}
	index, err := strconv.Atoi(c.PathValue("index"))
	if err != nil || index < 0 {
		return nil, badRequest("%q is not the number of an input", c.PathValue("index"))
	}
	found, isInMempool, err := e.findTransaction(c, id)
	if err != nil {
		return nil, err
	}
	if found == nil {
		return nil, notFound("Transaction not found")
	}
	if index >= len(found.Body.Inputs) {
		return nil, notFound("The transaction has no input %d", index)
	}
	transaction, isWhole := found.Body.DomainTransaction, true
	if found.Body.omitted != nil && found.Body.omitted[index] > 0 {
		whole, err := e.wholeTransaction(c, found)
		if err != nil {
			return nil, err
		}
		if whole != nil {
			transaction = whole
		} else {
			isWhole = false
		}
	}
	input := transaction.Inputs[index]
	coin, err := e.spentOutput(c.view, input, found.Acceptance, index)
	if err != nil {
		return nil, err
	}

	var analysis *scriptAnalysisJSON
	switch {
	case coin == nil:
		analysis = &scriptAnalysisJSON{Scripts: []*scriptJSON{}, Steps: []*scriptStepJSON{}, Result: scriptResultJSON{
			Status: scriptUnknown, Message: "The explorer does not know the coins this input spends, so it has no script to run.",
		}}
		if isWhole {
			analysis.Scripts = append(analysis.Scripts, e.renderScript("signature", &externalapi.ScriptPublicKey{Script: input.SignatureScript}))
		}
	case !isWhole:
		analysis = &scriptAnalysisJSON{Scripts: []*scriptJSON{e.renderScript("output", coin.ScriptPublicKey)}, Steps: []*scriptStepJSON{}, Result: scriptResultJSON{
			Status:  scriptUnknown,
			Message: "The signature is needed to run the script. The explorer does not keep those of ordinary payments, and the node does not have the block any more.",
		}}
	default:
		// The signature covers the coin too. The transaction can be one that others read
		transaction = transaction.Clone()
		transaction.Inputs[index].UTXOEntry = utxo.NewUTXOEntry(coin.Value, coin.ScriptPublicKey, false, 0)
		analysis = e.analyzeScripts(input.SignatureScript, coin.ScriptPublicKey, transaction, index, true)
	}
	analysis.Input = &scriptInputJSON{
		TransactionID: id.String(), Index: index, SigOpCount: input.SigOpCount, IsAccepted: found.Acceptance != nil,
		Sequence: strconv.FormatUint(input.Sequence, 10), LockTime: strconv.FormatUint(transaction.LockTime, 10),
	}
	if coin != nil {
		analysis.Input.Coin = e.renderOutput(txIDOf(&input.PreviousOutpoint.TransactionID), input.PreviousOutpoint.Index, coin)
		if isWhole {
			counted := txscript.GetPreciseSigOpCountWithFlags(input.SignatureScript, coin.ScriptPublicKey, scriptFlags)
			analysis.Input.CountedSigOps = &counted
		}
	}
	return &answer{value: analysis, maxAge: 1, fromNode: isInMempool}, nil
}

// wholeTransaction asks the node for a transaction whose signatures the index left out. It returns nil when the node
// has none of the transaction's blocks any more.
func (e *Explorer) wholeTransaction(c *call, transaction *Transaction) (*externalapi.DomainTransaction, error) {
	for _, block := range transaction.Blocks {
		record, err := c.view.Block(block.Hash)
		if err != nil {
			return nil, err
		}
		if record == nil {
			continue
		}
		position := slices.Index(record.TransactionIDs, transaction.ID)
		response, err := nodeCall(c.Context(), e.node, func(client *rpcclient.RPCClient) (*appmessage.GetBlockResponseMessage, error) {
			return client.GetBlock(block.Hash.String(), true)
		})
		if errors.Is(err, ErrNodeUnavailable) {
			return nil, err
		}
		if err != nil || response.Block == nil || position < 0 || position >= len(response.Block.Transactions) {
			continue // Pruned
		}
		whole, err := appmessage.RPCTransactionToDomainTransaction(response.Block.Transactions[position])
		if err != nil {
			return nil, err
		}
		// Another block can have the transaction with other signatures, but the hash is of those that were accepted
		if consensushashing.TransactionHash(whole).String() == transaction.Body.transactionHash() {
			return whole, nil
		}
	}
	return nil, nil
}
