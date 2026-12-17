package transactionvalidator

import (
	"sync"

	"github.com/QuantumDAG/QDAG/v2/domain/consensus/model"
	"github.com/QuantumDAG/QDAG/v2/domain/consensus/utils/txscript"
	"github.com/QuantumDAG/QDAG/v2/domain/dagconfig"
	"github.com/QuantumDAG/QDAG/v2/util/txmass"
)

// sigCacheSize sizes the Schnorr and ECDSA signature caches. A transaction's signatures are checked at
// mempool admission, again when template building validates it, when its block is validated and when
// each chain block merges it; only the first check should verify. With 10,000 entries and random
// eviction, a mempool holding more inputs than that - 12,000 transactions on testnet under a rothschild
// run - had about half its signatures evicted before they were checked again, and those checks run
// under the consensus lock. An entry holds the 32-byte hash and the serialized signature and key, about
// 170 bytes with map overhead and no pointers, so 100,000 of them is about 17 MB per cache.
const sigCacheSize = 100_000

// mldsa44SigCacheSize and mldsa44PublicKeyCacheSize size the ML-DSA-44 cache. A verified signature
// costs under 100 bytes, so the signature side is sized for many blocks' worth of spends; a parsed
// public key costs about 20 KB, so 2,000 of them is about 40 MB.
const (
	mldsa44SigCacheSize       = 100_000
	mldsa44PublicKeyCacheSize = 2_000
)

// transactionValidator exposes a set of validation classes, after which
// it's possible to determine whether either a transaction is valid
type transactionValidator struct {
	blockCoinbaseMaturity                   uint64
	databaseContext                         model.DBReader
	pastMedianTimeManager                   model.PastMedianTimeManager
	ghostdagDataStore                       model.GHOSTDAGDataStore
	daaBlocksStore                          model.DAABlocksStore
	enableNonNativeSubnetworks              bool
	maxCoinbasePayloadLength                uint64
	MergeSetSizeLimit                       uint64
	coinbasePayloadScriptPublicKeyMaxLength uint8
	sigCache                                *txscript.SigCache
	sigCacheECDSA                           *txscript.SigCacheECDSA
	mldsa44Cache                            *txscript.MLDSA44Cache
	scriptCache                             *scriptCache
	txMassCalculator                        *txmass.Calculator
	enginePool                              *sync.Pool

	// dagParams is the network's parameters.
	dagParams *dagconfig.Params
}

// New instantiates a new TransactionValidator
func New(blockCoinbaseMaturity uint64,
	enableNonNativeSubnetworks bool,
	maxCoinbasePayloadLength uint64,
	mergeSetSizeLimit uint64,
	coinbasePayloadScriptPublicKeyMaxLength uint8,
	databaseContext model.DBReader,
	pastMedianTimeManager model.PastMedianTimeManager,
	ghostdagDataStore model.GHOSTDAGDataStore,
	daaBlocksStore model.DAABlocksStore,
	txMassCalculator *txmass.Calculator,
	dagParams *dagconfig.Params,
) model.TransactionValidator {
	return &transactionValidator{
		blockCoinbaseMaturity:                   blockCoinbaseMaturity,
		enableNonNativeSubnetworks:              enableNonNativeSubnetworks,
		maxCoinbasePayloadLength:                maxCoinbasePayloadLength,
		MergeSetSizeLimit:                       mergeSetSizeLimit,
		coinbasePayloadScriptPublicKeyMaxLength: coinbasePayloadScriptPublicKeyMaxLength,
		databaseContext:                         databaseContext,
		pastMedianTimeManager:                   pastMedianTimeManager,
		ghostdagDataStore:                       ghostdagDataStore,
		daaBlocksStore:                          daaBlocksStore,
		sigCache:                                txscript.NewSigCache(sigCacheSize),
		sigCacheECDSA:                           txscript.NewSigCacheECDSA(sigCacheSize),
		mldsa44Cache:                            txscript.NewMLDSA44Cache(mldsa44SigCacheSize, mldsa44PublicKeyCacheSize),
		scriptCache:                             NewScriptCache(scriptCacheSize),
		txMassCalculator:                        txMassCalculator,
		dagParams:                               dagParams,
		enginePool: &sync.Pool{
			New: func() any {
				return &txscript.Engine{}
			},
		},
	}
}
