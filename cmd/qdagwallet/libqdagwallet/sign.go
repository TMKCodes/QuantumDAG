package libqdagwallet

import (
	"bytes"

	"github.com/QuantumDAG/QDAG/cmd/qdagwallet/libqdagwallet/bip32"
	"github.com/QuantumDAG/QDAG/cmd/qdagwallet/libqdagwallet/serialization"
	"github.com/QuantumDAG/QDAG/domain/consensus/model/externalapi"
	"github.com/QuantumDAG/QDAG/domain/consensus/utils/consensushashing"
	"github.com/QuantumDAG/QDAG/domain/consensus/utils/mldsa"
	"github.com/QuantumDAG/QDAG/domain/consensus/utils/txscript"
	"github.com/QuantumDAG/QDAG/domain/consensus/utils/utxo"
	"github.com/QuantumDAG/QDAG/domain/dagconfig"
	"github.com/QuantumDAG/QDAG/util"
	"github.com/pkg/errors"
)

func rawTxInSignature(extendedKey *bip32.ExtendedKey, tx *externalapi.DomainTransaction, idx int, hashType consensushashing.SigHashType,
	sighashReusedValues *consensushashing.SighashReusedValues, ecdsa bool,
) ([]byte, error) {
	privateKey := extendedKey.PrivateKey()
	if ecdsa {
		return txscript.RawTxInSignatureECDSA(tx, idx, hashType, privateKey, sighashReusedValues)
	}

	schnorrKeyPair, err := privateKey.ToSchnorr()
	if err != nil {
		return nil, err
	}

	return txscript.RawTxInSignature(tx, idx, hashType, schnorrKeyPair, sighashReusedValues)
}

// Sign signs the transaction with the given private keys
func Sign(params *dagconfig.Params, mnemonics []string, serializedPSTx []byte, ecdsa bool) ([]byte, error) {
	return SignWithImportedKeys(params, mnemonics, nil, serializedPSTx, ecdsa)
}

// SignWithImportedKeys signs the transaction with the given mnemonics, as Sign does, and with the keys of
// an imported wallet. importedKeys maps each imported key's extended public key
// (ImportedKeyExtendedPublicKey) to the imported key. A wallet has one or the other, so in practice only
// one of the two is given.
//
// Signers that match none of the transaction's keys are an error: each mnemonic on its own, as it always
// was for Sign, and the imported keys together. Imported keys are Schnorr keys and always sign with
// Schnorr.
func SignWithImportedKeys(params *dagconfig.Params, mnemonics []string, importedKeys map[string]*bip32.ExtendedKey,
	serializedPSTx []byte, ecdsa bool,
) ([]byte, error) {
	partiallySignedTransaction, err := serialization.DeserializePartiallySignedTransaction(serializedPSTx)
	if err != nil {
		return nil, err
	}
	prepareInputsForSigning(partiallySignedTransaction)

	for _, mnemonic := range mnemonics {
		signed, err := sign(params, mnemonic, partiallySignedTransaction, ecdsa)
		if err != nil {
			return nil, err
		}
		if !signed {
			return nil, errors.Errorf("Public key doesn't match any of the transaction public keys")
		}
	}

	if len(importedKeys) > 0 && !isTransactionFullySigned(partiallySignedTransaction) {
		signed, err := signWithImportedKeys(partiallySignedTransaction, importedKeys)
		if err != nil {
			return nil, err
		}
		if !signed {
			return nil, errors.Errorf("None of the imported keys matches the transaction public keys")
		}
	}
	return serialization.SerializePartiallySignedTransaction(partiallySignedTransaction)
}

// prepareInputsForSigning gives every input the UTXO entry and sig op count the signature hash covers.
func prepareInputsForSigning(partiallySignedTransaction *serialization.PartiallySignedTransaction) {
	for i, partiallySignedInput := range partiallySignedTransaction.PartiallySignedInputs {
		prevOut := partiallySignedInput.PrevOutput
		partiallySignedTransaction.Tx.Inputs[i].UTXOEntry = utxo.NewUTXOEntry(
			prevOut.Value,
			prevOut.ScriptPublicKey,
			false, // This is a fake value, because it's irrelevant for the signature
			0,     // This is a fake value, because it's irrelevant for the signature
		)
		partiallySignedTransaction.Tx.Inputs[i].SigOpCount = byte(len(partiallySignedInput.PubKeySignaturePairs))
	}
}

// signWithImportedKeys signs every input key that is one of the imported keys, and reports whether it
// signed any.
func signWithImportedKeys(partiallySignedTransaction *serialization.PartiallySignedTransaction,
	importedKeys map[string]*bip32.ExtendedKey,
) (bool, error) {
	sighashReusedValues := &consensushashing.SighashReusedValues{}
	signed := false
	for i, partiallySignedInput := range partiallySignedTransaction.PartiallySignedInputs {
		for _, pair := range partiallySignedInput.PubKeySignaturePairs {
			importedKey, ok := importedKeys[pair.ExtendedPublicKey]
			if !ok {
				continue
			}
			var err error
			pair.Signature, err = rawTxInSignature(importedKey, partiallySignedTransaction.Tx, i,
				consensushashing.SigHashAll, sighashReusedValues, false)
			if err != nil {
				return false, err
			}
			signed = true
		}
	}
	return signed, nil
}

// sign signs every input key the mnemonic derives, and reports whether it signed any. A transaction that
// is already fully signed needs nothing more, and counts as signed.
func sign(params *dagconfig.Params, mnemonic string, partiallySignedTransaction *serialization.PartiallySignedTransaction,
	ecdsa bool,
) (bool, error) {
	if isTransactionFullySigned(partiallySignedTransaction) {
		return true, nil
	}

	sighashReusedValues := &consensushashing.SighashReusedValues{}
	signed := false
	var mldsaBIP39SeedCache []byte
	for i, partiallySignedInput := range partiallySignedTransaction.PartiallySignedInputs {
		if level, isMLDSA := mldsaInputLevel(partiallySignedInput); isMLDSA {
			if mldsaBIP39SeedCache == nil {
				mldsaBIP39SeedCache = mldsaBIP39Seed(mnemonic)
			}
			signMLDSA := signMLDSAInput
			if partiallySignedInput.RedeemScript != nil && txscript.IsMultiSigMLDSARedeemScript(partiallySignedInput.RedeemScript) {
				signMLDSA = signMLDSAMultiSigInput
			}
			inputSigned, err := signMLDSA(params, level, mldsaBIP39SeedCache, partiallySignedTransaction, i, sighashReusedValues)
			if err != nil {
				return false, err
			}
			signed = signed || inputSigned
			continue
		}

		isMultisig := len(partiallySignedInput.PubKeySignaturePairs) > 1
		path := defaultPath(isMultisig)
		extendedKey, err := extendedKeyFromMnemonicAndPath(mnemonic, path, params)
		if err != nil {
			return false, err
		}

		derivedKey, err := extendedKey.DeriveFromPath(partiallySignedInput.DerivationPath)
		if err != nil {
			return false, err
		}

		derivedPublicKey, err := derivedKey.Public()
		if err != nil {
			return false, err
		}

		for _, pair := range partiallySignedInput.PubKeySignaturePairs {
			if pair.ExtendedPublicKey == derivedPublicKey.String() {
				pair.Signature, err = rawTxInSignature(derivedKey, partiallySignedTransaction.Tx, i, consensushashing.SigHashAll, sighashReusedValues, ecdsa)
				if err != nil {
					return false, err
				}

				signed = true
			}
		}
	}

	return signed, nil
}

// signMLDSAInput signs input idx, which spends a single-sig ML-DSA output - P2PKH, or P2SH of the
// P2PKH script - if this mnemonic owns it. It reports false, without error, when the key at the
// input's derivation path is not the one the output is locked to - the input belongs to another
// mnemonic.
func signMLDSAInput(params *dagconfig.Params, level mldsa.Level, bip39Seed []byte, partiallySignedTransaction *serialization.PartiallySignedTransaction, idx int,
	sighashReusedValues *consensushashing.SighashReusedValues,
) (bool, error) {
	partiallySignedInput := partiallySignedTransaction.PartiallySignedInputs[idx]
	if len(partiallySignedInput.PubKeySignaturePairs) != 1 {
		return false, errors.Errorf("%s input %d has %d signers; only single-sig is supported",
			level, idx, len(partiallySignedInput.PubKeySignaturePairs))
	}

	publicKey, privateKey, err := mldsaKeyFromBIP39Seed(level, bip39Seed, partiallySignedInput.DerivationPath, false)
	if err != nil {
		return false, err
	}
	publicKeyBytes := publicKey.Bytes()

	owned, err := mldsaSingleSigInputIsLockedTo(params, level, partiallySignedInput, publicKeyBytes)
	if err != nil {
		return false, errors.Wrapf(err, "input %d", idx)
	}
	if !owned {
		return false, nil
	}

	signature, err := signAndVerifyMLDSA(partiallySignedTransaction.Tx, idx, level, publicKeyBytes, privateKey, sighashReusedValues)
	if err != nil {
		return false, err
	}
	partiallySignedInput.PubKeySignaturePairs[0].Signature = append(signature, publicKeyBytes...)
	return true, nil
}

// signAndVerifyMLDSA signs input idx and checks the signature before anything else sees it. publicKey is the
// encoded key the output is locked to.
//
// A memory or CPU fault, or one an attacker causes, can make a wrong signature. Publishing that can leak the
// private key, and the node's refusal comes only after the signature has left this machine.
func signAndVerifyMLDSA(tx *externalapi.DomainTransaction, idx int, level mldsa.Level, publicKey []byte,
	privateKey mldsa.PrivateKey, sighashReusedValues *consensushashing.SighashReusedValues,
) ([]byte, error) {
	signature, err := txscript.RawTxInSignatureMLDSA(tx, idx, consensushashing.SigHashAll, privateKey, sighashReusedValues)
	if err != nil {
		return nil, err
	}
	hash, err := consensushashing.CalculateSignatureHashMLDSA(level, tx, idx, consensushashing.SigHashAll, sighashReusedValues)
	if err != nil {
		return nil, err
	}
	// Parsed from the bytes that go into the signature script, as a node will, rather than taken from the
	// key pair in memory.
	parsedPublicKey, err := mldsa.ParsePublicKey(level, publicKey)
	if err != nil {
		return nil, err
	}
	// The sighash type is the last byte.
	if !mldsa.Verify(parsedPublicKey, hash.ByteSlice(), signature[:len(signature)-1]) {
		return nil, errors.Errorf("input %d: the new %s signature does not verify, so it is discarded; "+
			"check this computer's memory and processor before signing again", idx, level)
	}
	return signature, nil
}

// mldsaSingleSigInputIsLockedTo reports whether input's output is locked to publicKey, in whichever
// single-sig ML-DSA form it takes.
func mldsaSingleSigInputIsLockedTo(params *dagconfig.Params, level mldsa.Level, input *serialization.PartiallySignedInput, publicKey []byte) (bool, error) {
	lockingScript := input.PrevOutput.ScriptPublicKey
	if input.RedeemScript != nil {
		// The redeem script travels with the unsigned transaction, so check it is the one the output
		// commits to before trusting the key hash in it.
		p2sh, err := txscript.PayToScriptHashScript(input.RedeemScript)
		if err != nil {
			return false, err
		}
		if !bytes.Equal(p2sh, lockingScript.Script) {
			return false, errors.New("the redeem script does not match the output it spends")
		}
		lockingScript = &externalapi.ScriptPublicKey{Script: input.RedeemScript, Version: lockingScript.Version}
	}

	scriptClass, address, err := txscript.ExtractScriptPubKeyAddress(lockingScript, params)
	if err != nil {
		return false, err
	}
	if lockedLevel, ok := scriptClass.MLDSALevel(); !ok || lockedLevel != level {
		return false, errors.Errorf("expected an %s address, got %T", level, address)
	}
	return bytes.Equal(address.ScriptAddress(), util.HashBlake2b(publicKey)), nil
}

func mldsaInputLevel(input *serialization.PartiallySignedInput) (level mldsa.Level, isMLDSA bool) {
	return MLDSACoinLevel(input.PrevOutput.ScriptPublicKey.Script, input.RedeemScript)
}

// IsMLDSAInput reports whether input spends an ML-DSA output of any level: a single-sig P2PKH, or a
// P2SH - single-sig or multisig - which the input marks by carrying its redeem script.
func IsMLDSAInput(input *serialization.PartiallySignedInput) bool {
	_, isMLDSA := mldsaInputLevel(input)
	return isMLDSA
}

// MLDSACoinLevel returns the ML-DSA level of a coin locked by scriptPublicKey and spent with
// redeemScript (nil unless it is ML-DSA P2SH), in any form, and false for a coin that is not ML-DSA.
func MLDSACoinLevel(scriptPublicKey []byte, redeemScript []byte) (level mldsa.Level, isMLDSA bool) {
	if redeemScript == nil {
		return txscript.GetScriptClass(scriptPublicKey).MLDSALevel()
	}
	if level, _, _, err := txscript.ExtractMultiSigMLDSARedeemScript(redeemScript); err == nil {
		return level, true
	}
	return txscript.GetScriptClass(redeemScript).MLDSALevel()
}

// signMLDSAMultiSigInput signs input idx, which spends an ML-DSA multisig P2SH output, in the slot
// of this mnemonic's key. It reports false, without error, when none of the redeem script's key
// hashes is this mnemonic's key at the input's derivation path.
func signMLDSAMultiSigInput(_ *dagconfig.Params, level mldsa.Level, bip39Seed []byte, partiallySignedTransaction *serialization.PartiallySignedTransaction,
	idx int, sighashReusedValues *consensushashing.SighashReusedValues,
) (bool, error) {
	partiallySignedInput := partiallySignedTransaction.PartiallySignedInputs[idx]

	// The redeem script travels with the unsigned transaction, so check it is the one the output
	// commits to before trusting its key hashes.
	p2sh, err := txscript.PayToScriptHashScript(partiallySignedInput.RedeemScript)
	if err != nil {
		return false, err
	}
	if !bytes.Equal(p2sh, partiallySignedInput.PrevOutput.ScriptPublicKey.Script) {
		return false, errors.Errorf("input %d: the redeem script does not match the output it spends", idx)
	}
	_, _, publicKeyHashes, err := txscript.ExtractMultiSigMLDSARedeemScript(partiallySignedInput.RedeemScript)
	if err != nil {
		return false, err
	}
	if len(publicKeyHashes) != len(partiallySignedInput.PubKeySignaturePairs) {
		return false, errors.Errorf("input %d: the redeem script has %d keys but the input has %d signers",
			idx, len(publicKeyHashes), len(partiallySignedInput.PubKeySignaturePairs))
	}

	publicKey, privateKey, err := mldsaKeyFromBIP39Seed(level, bip39Seed, partiallySignedInput.DerivationPath, true)
	if err != nil {
		return false, err
	}
	publicKeyBytes := publicKey.Bytes()
	publicKeyHash := util.HashBlake2b(publicKeyBytes)

	for slot, slotPublicKeyHash := range publicKeyHashes {
		if !bytes.Equal(slotPublicKeyHash, publicKeyHash) {
			continue
		}
		signature, err := signAndVerifyMLDSA(partiallySignedTransaction.Tx, idx, level, publicKeyBytes, privateKey, sighashReusedValues)
		if err != nil {
			return false, err
		}
		partiallySignedInput.PubKeySignaturePairs[slot].Signature = append(signature, publicKeyBytes...)
		return true, nil
	}
	return false, nil
}
