package coinbasemanager

import (
	"encoding/binary"
	"strconv"

	"github.com/QuantumDAG/QDAG/v2/domain/consensus/model/externalapi"
	"github.com/QuantumDAG/QDAG/v2/domain/consensus/ruleerrors"
	"github.com/QuantumDAG/QDAG/v2/domain/consensus/utils/hashes"
	"github.com/pkg/errors"
)

// coinbaseEntropy derives per-block entropy from the block's own full merge set
// (blues and reds, in their GHOSTDAG-canonical order, which starts with the
// selected parent) and DAA score. It's folded into the coinbase payload so that
// two blocks whose blue score, merge set and miner-supplied data would otherwise
// coincide (e.g. sibling blocks mined on the same parents) don't produce
// colliding coinbase transaction IDs. Every input is already-established
// consensus state, known identically at both block-build time and validation
// time, so this stays fully deterministic and verifiable.
//
// The block's own header timestamp (milliseconds) is folded in too. The merge set and DAA score are a
// pure function of a block's parent set, not of the individual block, so two sibling blocks built on
// the same tip would otherwise compute byte-identical entropy, and still produce colliding coinbase
// transaction IDs whenever they also share a miner script (always true for a solo miner or a
// fixed-address pool). timestamp must be the block's own timestamp: the candidate the builder is
// about to commit to its header when constructing, or the already-mined block's stored header value
// when validating (see coinbaseManager.blockTimestamp).
//
// Only the first 8 bytes of the underlying hash are kept: that's already far more
// collision resistance than this non-adversarial uniqueness check needs, and
// keeping it small avoids also having to raise the network-wide
// MaxCoinbasePayloadLength.
func coinbaseEntropy(ghostdagData *externalapi.BlockGHOSTDAGData, daaScore uint64, timestamp int64) [lengthOfEntropy]byte {
	hash := hashes.WithCoinbaseEntropyHashWriter(func(writer hashes.HashWriter) {
		for _, blockHash := range ghostdagData.MergeSetBlues() {
			writer.InfallibleWrite(blockHash.ByteSlice())
		}
		for _, blockHash := range ghostdagData.MergeSetReds() {
			writer.InfallibleWrite(blockHash.ByteSlice())
		}
		var daaScoreBytes [uint64Len]byte
		binary.LittleEndian.PutUint64(daaScoreBytes[:], daaScore)
		writer.InfallibleWrite(daaScoreBytes[:])

		var timestampBytes [uint64Len]byte
		binary.LittleEndian.PutUint64(timestampBytes[:], uint64(timestamp))
		writer.InfallibleWrite(timestampBytes[:])
	})

	var entropy [lengthOfEntropy]byte
	copy(entropy[:], hash.ByteSlice())
	return entropy
}

func scriptLengthByte(length int) byte {
	parsedLength, err := strconv.ParseUint(strconv.Itoa(length), 10, 8)
	if err != nil {
		panic(err)
	}
	var lengthBytes [8]byte
	binary.BigEndian.PutUint64(lengthBytes[:], parsedLength)
	return lengthBytes[7]
}

const (
	uint64Len                   = 8
	uint16Len                   = 2
	lengthOfSubsidy             = uint64Len
	lengthOfEntropy             = uint64Len
	lengthOfScriptPubKeyLength  = 1
	lengthOfVersionScriptPubKey = uint16Len
)

// prefixLength is the length of the fixed, consensus-derived payload prefix: blue score, subsidy and
// entropy.
const prefixLength = uint64Len + lengthOfSubsidy + lengthOfEntropy

// serializeCoinbasePayload builds the coinbase payload based on the provided scriptPubKey and extra
// data.
func (c *coinbaseManager) serializeCoinbasePayload(blueScore uint64,
	coinbaseData *externalapi.DomainCoinbaseData, subsidy uint64, entropy [lengthOfEntropy]byte,
) ([]byte, error) {
	scriptLengthOfScriptPubKey := len(coinbaseData.ScriptPublicKey.Script)
	if scriptLengthOfScriptPubKey > int(c.coinbasePayloadScriptPublicKeyMaxLength) {
		return nil, errors.Wrapf(ruleerrors.ErrBadCoinbasePayloadLen, "coinbase's payload script public key is "+
			"longer than the max allowed length of %d", c.coinbasePayloadScriptPublicKeyMaxLength)
	}
	scriptLengthOfScriptPubKeyByte := scriptLengthByte(scriptLengthOfScriptPubKey)

	payload := make([]byte, prefixLength+lengthOfVersionScriptPubKey+lengthOfScriptPubKeyLength+scriptLengthOfScriptPubKey+len(coinbaseData.ExtraData))
	binary.LittleEndian.PutUint64(payload[:uint64Len], blueScore)
	binary.LittleEndian.PutUint64(payload[uint64Len:uint64Len+lengthOfSubsidy], subsidy)
	copy(payload[uint64Len+lengthOfSubsidy:prefixLength], entropy[:])

	binary.LittleEndian.PutUint16(payload[prefixLength:], coinbaseData.ScriptPublicKey.Version)
	payload[prefixLength+lengthOfVersionScriptPubKey] = scriptLengthOfScriptPubKeyByte
	copy(payload[prefixLength+lengthOfVersionScriptPubKey+lengthOfScriptPubKeyLength:], coinbaseData.ScriptPublicKey.Script)
	copy(payload[prefixLength+lengthOfVersionScriptPubKey+lengthOfScriptPubKeyLength+scriptLengthOfScriptPubKey:], coinbaseData.ExtraData)

	return payload, nil
}

// ModifyCoinbasePayload modifies the coinbase payload based on the provided scriptPubKey and extra
// data, keeping its consensus-derived prefix.
func ModifyCoinbasePayload(payload []byte, coinbaseData *externalapi.DomainCoinbaseData, coinbasePayloadScriptPublicKeyMaxLength uint8) ([]byte, error) {
	scriptLengthOfScriptPubKey := len(coinbaseData.ScriptPublicKey.Script)
	if scriptLengthOfScriptPubKey > int(coinbasePayloadScriptPublicKeyMaxLength) {
		return nil, errors.Wrapf(ruleerrors.ErrBadCoinbasePayloadLen, "coinbase's payload script public key is "+
			"longer than the max allowed length of %d", coinbasePayloadScriptPublicKeyMaxLength)
	}
	scriptLengthOfScriptPubKeyByte := scriptLengthByte(scriptLengthOfScriptPubKey)

	newPayloadLen := prefixLength + lengthOfVersionScriptPubKey + lengthOfScriptPubKeyLength + scriptLengthOfScriptPubKey + len(coinbaseData.ExtraData)
	if len(payload) != newPayloadLen {
		newPayload := make([]byte, newPayloadLen)
		copyLength := prefixLength
		if len(payload) < copyLength {
			copyLength = len(payload)
		}
		copy(newPayload, payload[:copyLength])
		payload = newPayload
	}

	binary.LittleEndian.PutUint16(payload[prefixLength:prefixLength+lengthOfVersionScriptPubKey], coinbaseData.ScriptPublicKey.Version)
	payload[prefixLength+lengthOfVersionScriptPubKey] = scriptLengthOfScriptPubKeyByte
	copy(payload[prefixLength+lengthOfVersionScriptPubKey+lengthOfScriptPubKeyLength:], coinbaseData.ScriptPublicKey.Script)
	copy(payload[prefixLength+lengthOfVersionScriptPubKey+lengthOfScriptPubKeyLength+scriptLengthOfScriptPubKey:], coinbaseData.ExtraData)

	return payload, nil
}

// genesisPrefixLength is the payload prefix of the genesis blocks' coinbases, which predate the
// entropy field: the blue score and the subsidy only.
const genesisPrefixLength = uint64Len + lengthOfSubsidy

// ExtractCoinbaseDataBlueScoreAndSubsidy deserializes the coinbase payload to its component
// (scriptPubKey, extra data, and subsidy).
func (c *coinbaseManager) ExtractCoinbaseDataBlueScoreAndSubsidy(coinbaseTx *externalapi.DomainTransaction) (
	blueScore uint64, coinbaseData *externalapi.DomainCoinbaseData, subsidy uint64, err error,
) {
	return c.extractCoinbasePayload(coinbaseTx, prefixLength)
}

// extractCoinbaseOf is ExtractCoinbaseDataBlueScoreAndSubsidy for the coinbase of blockHash, which
// may be genesis: a genesis block appears in its children's merge sets, and its coinbase has the
// shorter genesis prefix.
func (c *coinbaseManager) extractCoinbaseOf(blockHash *externalapi.DomainHash,
	coinbaseTx *externalapi.DomainTransaction,
) (blueScore uint64, coinbaseData *externalapi.DomainCoinbaseData, subsidy uint64, err error) {
	if blockHash.Equal(c.genesisHash) {
		return c.extractCoinbasePayload(coinbaseTx, genesisPrefixLength)
	}
	return c.extractCoinbasePayload(coinbaseTx, prefixLength)
}

func (c *coinbaseManager) extractCoinbasePayload(coinbaseTx *externalapi.DomainTransaction, prefixLength int) (
	blueScore uint64, coinbaseData *externalapi.DomainCoinbaseData, subsidy uint64, err error,
) {
	minLength := prefixLength + lengthOfVersionScriptPubKey + lengthOfScriptPubKeyLength
	if len(coinbaseTx.Payload) < minLength {
		return 0, nil, 0, errors.Wrapf(ruleerrors.ErrBadCoinbasePayloadLen,
			"coinbase payload is less than the minimum length of %d", minLength)
	}

	blueScore = binary.LittleEndian.Uint64(coinbaseTx.Payload[:uint64Len])
	subsidy = binary.LittleEndian.Uint64(coinbaseTx.Payload[uint64Len : uint64Len+lengthOfSubsidy])

	scriptPubKeyVersion := binary.LittleEndian.Uint16(coinbaseTx.Payload[prefixLength : prefixLength+uint16Len])

	scriptPubKeyScriptLength := coinbaseTx.Payload[prefixLength+lengthOfVersionScriptPubKey]

	if scriptPubKeyScriptLength > c.coinbasePayloadScriptPublicKeyMaxLength {
		return 0, nil, 0, errors.Wrapf(ruleerrors.ErrBadCoinbasePayloadLen, "coinbase's payload script public key is "+
			"longer than the max allowed length of %d", c.coinbasePayloadScriptPublicKeyMaxLength)
	}

	if len(coinbaseTx.Payload) < minLength+int(scriptPubKeyScriptLength) {
		return 0, nil, 0, errors.Wrapf(ruleerrors.ErrBadCoinbasePayloadLen,
			"coinbase payload doesn't have enough bytes to contain a script public key of %d bytes", scriptPubKeyScriptLength)
	}
	scriptEnd := prefixLength + lengthOfVersionScriptPubKey + lengthOfScriptPubKeyLength + int(scriptPubKeyScriptLength)
	scriptPubKeyScript := coinbaseTx.Payload[prefixLength+lengthOfVersionScriptPubKey+lengthOfScriptPubKeyLength : scriptEnd]

	return blueScore, &externalapi.DomainCoinbaseData{
		ScriptPublicKey: &externalapi.ScriptPublicKey{Script: scriptPubKeyScript, Version: scriptPubKeyVersion},
		ExtraData:       coinbaseTx.Payload[scriptEnd:],
	}, subsidy, nil
}
