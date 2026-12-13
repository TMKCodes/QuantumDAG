package main

import (
	"math"
	"math/rand/v2"

	"github.com/QuantumDAG/QDAG/v2/domain/consensus/model/externalapi"
	"github.com/QuantumDAG/QDAG/v2/domain/consensus/utils/consensushashing"
	"github.com/QuantumDAG/QDAG/v2/domain/consensus/utils/constants"
	"github.com/QuantumDAG/QDAG/v2/domain/consensus/utils/subnetworks"
	"github.com/QuantumDAG/QDAG/v2/domain/consensus/utils/utxo"
	"github.com/QuantumDAG/QDAG/v2/domain/dagconfig"
	"github.com/QuantumDAG/QDAG/v2/domain/miningmanager/mempool"
	"github.com/QuantumDAG/QDAG/v2/util/txmass"
	"github.com/pkg/errors"
)

// spamFreeExtraOutputs is how many more outputs than inputs a transaction may have before the
// mempool demands a fee of 1 QDAG per extra output, or refuses it as spam (validateTransaction).
const spamFreeExtraOutputs = 2

// compoundMassLimit is the mass above which the mempool counts a transaction as compound and
// rate-limits it to 10 a minute per sending address (looksLikeCompoundTransaction).
const compoundMassLimit = mempool.MaximumStandardTransactionMass / 2

type txKind uint8

const (
	txPayment txKind = iota
	txSplit
)

var errCoinsTooSmall = errors.New("the coins cannot pay the fee and a minimum output")

type txBuilder struct {
	keys           *runKeys
	massCalculator *txmass.Calculator

	feeRate       float64
	minOutput     uint64
	maxPayment    uint64
	minSplitValue uint64
	splitOutputs  int
	singleOutput  bool

	// signatureScriptSize is the size of the key's signature script, measured once so that mass is
	// computed before signing. Schnorr, ECDSA and ML-DSA-44 signatures all have a fixed size.
	signatureScriptSize int
}

func newTxBuilder(cfg *configFlags, keys *runKeys, params *dagconfig.Params) (*txBuilder, error) {
	b := &txBuilder{
		keys:           keys,
		massCalculator: txmass.NewCalculator(params.MassPerTxByte, params.MassPerScriptPubKeyByte, params.MassPerSigOp),
		feeRate:        cfg.FeeRate,
		minOutput:      cfg.MinOutput,
		maxPayment:     cfg.MaxPayment,
		minSplitValue:  cfg.MinSplitValue,
		splitOutputs:   cfg.SplitOutputs,
		singleOutput:   cfg.SingleOutput,
	}
	size, err := b.measureSignatureScript()
	if err != nil {
		return nil, err
	}
	b.signatureScriptSize = size

	inputs := max(cfg.Inputs, 1)
	if mass := b.paymentMass(inputs); mass > compoundMassLimit {
		maxInputs := 1
		for maxInputs < inputs && b.paymentMass(maxInputs+1) <= compoundMassLimit {
			maxInputs++
		}
		return nil, errors.Errorf("--inputs %d: a %s payment with that many inputs has mass %d, over the %d "+
			"from which the mempool rate-limits it as compound; use --inputs %d or fewer",
			inputs, keys.keyType, mass, compoundMassLimit, maxInputs)
	}
	return b, nil
}

// paymentMass is the mass of a payment with inputCount inputs to the largest destination, with change.
func (b *txBuilder) paymentMass(inputCount int) uint64 {
	largest := b.keys.spendScripts[0]
	for _, script := range b.keys.spendScripts {
		if len(script.Script) > len(largest.Script) {
			largest = script
		}
	}
	return b.mass(inputCount, []*externalapi.ScriptPublicKey{largest, b.keys.myScript})
}

func (b *txBuilder) measureSignatureScript() (int, error) {
	probe := &coin{entry: utxo.NewUTXOEntry(1, b.keys.myScript, false, 1)}
	tx := b.transaction([]*coin{probe}, []*externalapi.DomainTransactionOutput{{Value: 1, ScriptPublicKey: b.keys.myScript}})
	err := b.sign(tx)
	if err != nil {
		return 0, err
	}
	return len(tx.Inputs[0].SignatureScript), nil
}

// minUsable is the smallest coin that can still pay itself to one output: anything less is dust to
// this tool.
func (b *txBuilder) minUsable() uint64 {
	return b.minOutput + b.fee(1, []*externalapi.ScriptPublicKey{b.keys.myScript})
}

// fee returns the fee a transaction with inputCount inputs and the given output scripts pays: the
// mass at the configured rate, plus the 1 QDAG per extra output the mempool charges beyond
// spamFreeExtraOutputs. Mass depends only on sizes, not on amounts, so it is computed with placeholder
// amounts and signature scripts of the real size.
func (b *txBuilder) fee(inputCount int, outputScripts []*externalapi.ScriptPublicKey) uint64 {
	return b.feeForMass(b.mass(inputCount, outputScripts), inputCount, len(outputScripts))
}

func (b *txBuilder) feeForMass(mass uint64, inputCount, outputCount int) uint64 {
	fee := uint64(math.Ceil(float64(mass) * b.feeRate))
	if extra := outputCount - inputCount; extra > spamFreeExtraOutputs {
		fee = max(fee, uint64(extra)*constants.SompiPerQuantumDAG)
	}
	return fee
}

func (b *txBuilder) mass(inputCount int, outputScripts []*externalapi.ScriptPublicKey) uint64 {
	inputs := make([]*externalapi.DomainTransactionInput, inputCount)
	for i := range inputs {
		inputs[i] = &externalapi.DomainTransactionInput{
			SignatureScript: make([]byte, b.signatureScriptSize),
			SigOpCount:      1,
		}
	}
	outputs := make([]*externalapi.DomainTransactionOutput, len(outputScripts))
	for i, script := range outputScripts {
		outputs[i] = &externalapi.DomainTransactionOutput{ScriptPublicKey: script}
	}
	return b.massCalculator.CalculateTransactionMass(&externalapi.DomainTransaction{
		Version:      constants.MaxTransactionVersion,
		Inputs:       inputs,
		Outputs:      outputs,
		SubnetworkID: subnetworks.SubnetworkIDNative,
	})
}

// build spends coins. With split set and the coins large enough it splits them into up to
// splitOutputs coins back to this key, to grow the pool; otherwise it pays a random amount to a
// random spend address and returns the change. It returns errCoinsTooSmall for coins that cannot pay
// for any output.
func (b *txBuilder) build(coins []*coin, split bool, rng *rand.Rand) (*externalapi.DomainTransaction, txKind, uint64, error) {
	total := uint64(0)
	for _, c := range coins {
		total += c.entry.Amount()
	}

	if split {
		if outputs, fee, ok := b.splitOutputsFor(len(coins), total); ok {
			tx, err := b.signed(coins, outputs)
			return tx, txSplit, fee, err
		}
	}

	outputs, fee, err := b.paymentOutputsFor(len(coins), total, rng)
	if err != nil {
		return nil, txPayment, 0, err
	}
	tx, err := b.signed(coins, outputs)
	return tx, txPayment, fee, err
}

func (b *txBuilder) splitOutputsFor(inputCount int, total uint64) ([]*externalapi.DomainTransactionOutput, uint64, bool) {
	for count := b.splitOutputs; count >= 2; count-- {
		scripts := make([]*externalapi.ScriptPublicKey, count)
		for i := range scripts {
			scripts[i] = b.keys.myScript
		}
		mass := b.mass(inputCount, scripts)
		if mass > compoundMassLimit {
			continue
		}
		fee := b.feeForMass(mass, inputCount, count)
		if total < fee || (total-fee)/uint64(count) < b.minSplitValue {
			continue
		}
		share := (total - fee) / uint64(count)
		outputs := make([]*externalapi.DomainTransactionOutput, count)
		for i := range outputs {
			outputs[i] = &externalapi.DomainTransactionOutput{Value: share, ScriptPublicKey: b.keys.myScript}
		}
		outputs[0].Value += (total - fee) - share*uint64(count)
		return outputs, fee, true
	}
	return nil, 0, false
}

func (b *txBuilder) paymentOutputsFor(inputCount int, total uint64, rng *rand.Rand) (
	[]*externalapi.DomainTransactionOutput, uint64, error,
) {
	destination := b.keys.spendScripts[rng.IntN(len(b.keys.spendScripts))]

	if !b.singleOutput {
		fee := b.fee(inputCount, []*externalapi.ScriptPublicKey{destination, b.keys.myScript})
		payment := b.minOutput + rng.Uint64N(b.maxPayment-b.minOutput+1)
		if total >= payment+fee+b.minOutput {
			return []*externalapi.DomainTransactionOutput{
				{Value: payment, ScriptPublicKey: destination},
				{Value: total - payment - fee, ScriptPublicKey: b.keys.myScript},
			}, fee, nil
		}
	}

	// One output: everything the fee leaves goes to the destination. Without --single-output this is
	// a coin too small to pay and keep change, which rothschild also sent whole.
	fee := b.fee(inputCount, []*externalapi.ScriptPublicKey{destination})
	if total < fee+b.minOutput {
		return nil, 0, errCoinsTooSmall
	}
	return []*externalapi.DomainTransactionOutput{{Value: total - fee, ScriptPublicKey: destination}}, fee, nil
}

func (b *txBuilder) signed(coins []*coin, outputs []*externalapi.DomainTransactionOutput) (*externalapi.DomainTransaction, error) {
	tx := b.transaction(coins, outputs)
	err := b.sign(tx)
	if err != nil {
		return nil, err
	}
	return tx, nil
}

func (b *txBuilder) transaction(coins []*coin, outputs []*externalapi.DomainTransactionOutput) *externalapi.DomainTransaction {
	inputs := make([]*externalapi.DomainTransactionInput, len(coins))
	for i, c := range coins {
		inputs[i] = &externalapi.DomainTransactionInput{
			PreviousOutpoint: c.outpoint,
			SigOpCount:       1,
			UTXOEntry:        c.entry,
		}
	}
	return &externalapi.DomainTransaction{
		Version:      constants.MaxTransactionVersion,
		Inputs:       inputs,
		Outputs:      outputs,
		LockTime:     0,
		SubnetworkID: subnetworks.SubnetworkIDNative,
		Gas:          0,
		Payload:      nil,
	}
}

func (b *txBuilder) sign(tx *externalapi.DomainTransaction) error {
	reusedValues := &consensushashing.SighashReusedValues{}
	for i, input := range tx.Inputs {
		signatureScript, err := b.keys.signer.signatureScript(tx, i, reusedValues)
		if err != nil {
			return err
		}
		input.SignatureScript = signatureScript
	}
	return nil
}
