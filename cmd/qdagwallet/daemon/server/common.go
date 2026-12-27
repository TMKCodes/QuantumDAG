package server

import (
	"github.com/QuantumDAG/QDAG/v2/cmd/qdagwallet/keys"
	"github.com/QuantumDAG/QDAG/v2/cmd/qdagwallet/libqdagwallet"
	"github.com/QuantumDAG/QDAG/v2/domain/consensus/model/externalapi"
	"github.com/QuantumDAG/QDAG/v2/domain/consensus/utils/mldsa"
)

type walletUTXO struct {
	Outpoint  *externalapi.DomainOutpoint
	UTXOEntry externalapi.UTXOEntry
	address   *walletAddress
}

// walletAddress is an address the wallet holds the key of: one derived from its own extended public keys
// at index in keyChain, or, when imported is set, an imported key's address (and the other fields are
// zero).
type walletAddress struct {
	index         uint32
	cosignerIndex uint32
	keyChain      uint8
	imported      *keys.ImportedKey
	// mldsa marks the ML-DSA address of mldsaLevel at this index. It shares the derivation path with the
	// secp256k1 addresses and the other levels at the same index but is a different key, so it must not
	// compare equal to them - otherwise --from-address on one would select the others' coins too.
	mldsa      bool
	mldsaLevel mldsa.Level
	// mldsaForm is how the ML-DSA key locks the address, when mldsa is set. The zero value is
	// P2PKH. A multisig wallet's ML-DSA addresses are always its multisig P2SH, and keep the zero
	// value.
	mldsaForm libqdagwallet.MLDSAAddressForm
}
