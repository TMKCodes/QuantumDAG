package explorer

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"math"
	"slices"
	"strings"

	"github.com/QuantumDAG/QDAG/v2/domain/consensus/database/serialization"
	"github.com/QuantumDAG/QDAG/v2/domain/consensus/model/externalapi"
	"github.com/QuantumDAG/QDAG/v2/domain/consensus/utils/consensushashing"
	"github.com/QuantumDAG/QDAG/v2/domain/consensus/utils/constants"
	"github.com/QuantumDAG/QDAG/v2/domain/consensus/utils/mldsa"
	"github.com/QuantumDAG/QDAG/v2/domain/consensus/utils/txscript"
	"github.com/QuantumDAG/QDAG/v2/util/txmass"
	"github.com/cockroachdb/pebble/v2"
	"github.com/pkg/errors"
	"google.golang.org/protobuf/proto"
)

// omittedMarker starts the record of a transaction that lacks signature scripts. No protobuf message starts with a
// zero byte, and the others are one.
const omittedMarker = 0

// signedTransaction is a transaction that may lack signature scripts. Those that spend from an ordinary address hold a
// signature and at most the public key: nothing but proof of what the node has checked. An ML-DSA one is
// 3.7 to 7.2 KB, ten to twenty times the rest of the transaction. The transaction's ID does not cover them, but its hash and mass do.
type signedTransaction struct {
	*externalapi.DomainTransaction
	// hash is only set when a script is missing.
	hash Hash
	// omitted has the length of every input's missing script, 0 for one that is there. It is nil when none is missing.
	omitted []uint64
}

func (t *signedTransaction) transactionHash() string {
	if t.omitted != nil {
		return t.hash.String()
	}
	return consensushashing.TransactionHash(t.DomainTransaction).String()
}

// mass only depends on the length of a signature script.
func (t *signedTransaction) mass(calculator *txmass.Calculator) uint64 {
	if t.omitted == nil {
		return calculator.CalculateTransactionMass(t.DomainTransaction)
	}
	whole := t.DomainTransaction.Clone()
	for i, length := range t.omitted {
		if length > 0 {
			whole.Inputs[i].SignatureScript = make([]byte, length)
		}
	}
	return calculator.CalculateTransactionMass(whole)
}

// signsOnly returns whether spending the coin takes a signature and nothing else. Spending from a script hash shows the
// script for the first time, and from a multisig hash the public keys, so those are worth keeping.
func signsOnly(coin *Coin) bool {
	if coin.Script == nil || coin.Script.Version > constants.MaxScriptPublicKeyVersion {
		return false
	}
	switch txscript.GetScriptClass(coin.Script.Script) {
	case txscript.PubKeyTy, txscript.PubKeyECDSATy, txscript.PubKeyHashTy, txscript.PubKeyHashECDSATy,
		txscript.PubKeyHashMLDSA44Ty, txscript.PubKeyHashMLDSA65Ty, txscript.PubKeyHashMLDSA87Ty:
		return true
	}
	return false
}

// signatureOpcodes are the instructions that check signatures, with the kind they check.
var signatureOpcodes = map[byte]string{
	txscript.OpCheckSig: "Schnorr", txscript.OpCheckSigVerify: "Schnorr", txscript.OpCheckSigECDSA: "ECDSA",
	txscript.OpCheckMultiSig: "Schnorr", txscript.OpCheckMultiSigVerify: "Schnorr", txscript.OpCheckMultiSigECDSA: "ECDSA",
	txscript.OpCheckSigMLDSA44: mldsa.Level44.String(), txscript.OpCheckSigMLDSA65: mldsa.Level65.String(),
	txscript.OpCheckSigMLDSA87: mldsa.Level87.String(),
}

// signatureTypeOf returns the kind of signature that spending a coin took, such as ML-DSA-87, and for a multisig how many of
// how many keys had to sign, such as "2 of 3". The kind is empty when the scripts do not tell: when they check no signature,
// or have branches, of which another one may have run.
func signatureTypeOf(script *externalapi.ScriptPublicKey, signatureScript []byte) (kind, multisig string) {
	// Nodes do not run scripts of later versions
	if script == nil || script.Version > constants.MaxScriptPublicKeyVersion {
		return "", ""
	}
	code := script.Script
	if txscript.IsPayToScriptHash(script) {
		// The script with that hash is the last item the spender shows
		shown, err := txscript.Instructions(signatureScript)
		if err != nil || len(shown) == 0 {
			return "", ""
		}
		code = shown[len(shown)-1].Data
	}
	if level, required, keys, err := txscript.ExtractMultiSigMLDSARedeemScript(code); err == nil {
		return level.String(), fmt.Sprintf("%d of %d", required, len(keys))
	}
	if required, keys, _, err := txscript.ExtractMultiSigScriptInfo(code); err == nil {
		multisig = fmt.Sprintf("%d of %d", required, len(keys))
	}
	instructions, err := txscript.Instructions(code)
	if err != nil {
		return "", ""
	}
	var kinds []string
	for i := range instructions {
		if opcode := instructions[i].Opcode; opcode == txscript.OpIf || opcode == txscript.OpNotIf {
			return "", ""
		}
		if name, ok := signatureOpcodes[instructions[i].Opcode]; ok && !slices.Contains(kinds, name) {
			kinds = append(kinds, name)
		}
	}
	return strings.Join(kinds, " and "), multisig
}

// omitSignatures returns the transaction without the scripts that are only signatures. coins are what its inputs spend.
func omitSignatures(transaction *externalapi.DomainTransaction, coins []Coin) *signedTransaction {
	result := &signedTransaction{DomainTransaction: transaction}
	if len(coins) != len(transaction.Inputs) {
		return result
	}
	for i, input := range transaction.Inputs {
		if len(input.SignatureScript) == 0 || !signsOnly(&coins[i]) {
			continue
		}
		if result.omitted == nil {
			result.omitted = make([]uint64, len(transaction.Inputs))
			result.hash = hashOf(consensushashing.TransactionHash(transaction))
			result.DomainTransaction = transaction.Clone()
		}
		result.omitted[i] = uint64(len(input.SignatureScript))
		result.Inputs[i].SignatureScript = nil
	}
	return result
}

func (t *signedTransaction) encode() ([]byte, error) {
	var e encoder
	if t.omitted != nil {
		e = append(e, omittedMarker)
		e.hash(t.hash)
		e.uint(uint64(len(t.omitted)))
		for _, length := range t.omitted {
			e.uint(length)
		}
	}
	data, err := proto.MarshalOptions{}.MarshalAppend(e, serialization.DomainTransactionToDbTransaction(t.DomainTransaction))
	return data, errors.WithStack(err)
}

func decodeTransaction(data []byte) (*signedTransaction, error) {
	result := &signedTransaction{}
	if len(data) > 0 && data[0] == omittedMarker {
		d := decoder{data: data[1:]}
		result.hash = d.hash()
		n := d.uint()
		if d.err != nil || n > uint64(len(d.data)) {
			return nil, errors.New("the transaction record is cut short")
		}
		result.omitted = make([]uint64, n)
		for i := range result.omitted {
			// The transaction it belongs to was far below this, so a longer one is a broken record.
			if result.omitted[i] = d.uint(); result.omitted[i] > math.MaxInt32 {
				return nil, errors.New("the transaction record is broken")
			}
		}
		if d.err != nil {
			return nil, d.err
		}
		data = d.data
	}
	dbTransaction := &serialization.DbTransaction{}
	err := proto.Unmarshal(data, dbTransaction)
	if err != nil {
		return nil, errors.WithStack(err)
	}
	result.DomainTransaction, err = serialization.DbTransactionToDomainTransaction(dbTransaction)
	if err == nil && result.omitted != nil && len(result.omitted) != len(result.Inputs) {
		err = errors.New("the transaction record is broken")
	}
	return result, err
}

// upgradeBatchSize is how many bytes of an upgrade are written at once.
const upgradeBatchSize = 4 << 20

// upgrade brings an index of the version before to this one: it takes out the signatures, unless they are to be kept,
// and gives the disk space back. Everything can be read meanwhile, as both kinds of records can be. After an
// interruption it goes on with what is left.
func (s *Store) upgrade(ctx context.Context, state *State) (*State, error) {
	upgraded := *state
	upgraded.Schema = schemaVersion
	upgraded.OmittingSignatures = !s.keepSignatures
	// First of all, so that a program of the version before does not read the new records.
	if err := s.writeState(&upgraded); err != nil || s.keepSignatures {
		return &upgraded, err
	}
	log.Infof("Taking the signatures of ordinary payments out of the index. This happens once")
	changed, saved, err := s.omitStoredSignatures(ctx)
	if err != nil {
		return nil, err
	}
	upgraded.OmittingSignatures = false
	if err := s.writeState(&upgraded); err != nil {
		return nil, err
	}
	log.Infof("Took %d MB of signatures out of %d transactions. Giving the disk space back", saved>>20, changed)
	// All of it, because this also compresses the old records the way new ones are.
	if err := s.db.Compact(ctx, []byte{0}, []byte{0xff}, true); err != nil {
		if ctx.Err() != nil {
			return nil, ctx.Err()
		}
		return nil, errors.WithStack(err)
	}
	log.Infof("The index takes %d MB now", s.SizeOnDisk()>>20)
	return &upgraded, nil
}

func (s *Store) writeState(state *State) error {
	data, err := json.Marshal(state)
	if err != nil {
		return errors.WithStack(err)
	}
	return errors.WithStack(s.db.Set([]byte{keyState}, data, pebble.Sync))
}

func (s *Store) omitStoredSignatures(ctx context.Context) (changed, saved int, err error) {
	view := s.View()
	defer view.Close()
	batch := s.db.NewBatch()
	defer func() { _ = batch.Close() }()

	// A transaction's body comes right before the rest of it
	var bodyKey, body []byte
	err = view.scanPrefix([]byte{keyTransaction}, false, func(k, value []byte) (bool, error) {
		switch k[33] {
		case partBody:
			bodyKey, body = append(bodyKey[:0], k...), append(body[:0], value...)
			return true, ctx.Err()
		case partBlock:
			return true, nil
		}
		if len(bodyKey) == 0 || !bytes.Equal(bodyKey[:33], k[:33]) || len(body) == 0 || body[0] == omittedMarker {
			return true, nil
		}
		acceptance, err := decodeAcceptance(value)
		if err != nil {
			return false, errors.Wrapf(err, "record %x", k)
		}
		if len(acceptance.Inputs) == 0 {
			return true, nil
		}
		transaction, err := decodeTransaction(body)
		if err != nil {
			return false, errors.Wrapf(err, "record %x", bodyKey)
		}
		without := omitSignatures(transaction.DomainTransaction, acceptance.Inputs)
		if without.omitted == nil {
			return true, nil
		}
		data, err := without.encode()
		if err != nil {
			return false, err
		}
		changed++
		saved += len(body) - len(data)
		if err := batch.Set(bodyKey, data, nil); err != nil {
			return false, errors.WithStack(err)
		}
		if batch.Len() < upgradeBatchSize {
			return true, nil
		}
		if err := batch.Commit(pebble.NoSync); err != nil {
			return false, errors.WithStack(err)
		}
		if err := batch.Close(); err != nil {
			return false, errors.WithStack(err)
		}
		batch = s.db.NewBatch()
		return true, nil
	})
	if err != nil {
		return 0, 0, err
	}
	return changed, saved, errors.WithStack(batch.Commit(pebble.Sync))
}
