package bip32

import "github.com/pkg/errors"

// BitcoinMainnetPrivate is the version that is used for
// bitcoin mainnet bip32 private extended keys.
// Ecnodes to xprv in base58.
var BitcoinMainnetPrivate = [4]byte{
	0x04,
	0x88,
	0xad,
	0xe4,
}

// BitcoinMainnetPublic is the version that is used for
// bitcoin mainnet bip32 public extended keys.
// Ecnodes to xpub in base58.
var BitcoinMainnetPublic = [4]byte{
	0x04,
	0x88,
	0xb2,
	0x1e,
}

// QuantumDAGMainnetPrivate is the version that is used for
// quantumdag mainnet bip32 private extended keys.
// Ecnodes to xprv in base58.
var QuantumDAGMainnetPrivate = [4]byte{
	0x03,
	0x8f,
	0x2e,
	0xf4,
}

// QuantumDAGMainnetPublic is the version that is used for
// quantumdag mainnet bip32 public extended keys.
// Ecnodes to kpub in base58.
var QuantumDAGMainnetPublic = [4]byte{
	0x03,
	0x8f,
	0x33,
	0x2e,
}

// QuantumDAGTestnetPrivate is the version that is used for
// quantumdag testnet bip32 public extended keys.
// Ecnodes to ktrv in base58.
var QuantumDAGTestnetPrivate = [4]byte{
	0x03,
	0x90,
	0x9e,
	0x07,
}

// QuantumDAGTestnetPublic is the version that is used for
// quantumdag testnet bip32 public extended keys.
// Ecnodes to ktub in base58.
var QuantumDAGTestnetPublic = [4]byte{
	0x03,
	0x90,
	0xa2,
	0x41,
}

// QuantumDAGDevnetPrivate is the version that is used for
// quantumdag devnet bip32 public extended keys.
// Ecnodes to kdrv in base58.
var QuantumDAGDevnetPrivate = [4]byte{
	0x03,
	0x8b,
	0x3d,
	0x80,
}

// QuantumDAGDevnetPublic is the version that is used for
// quantumdag devnet bip32 public extended keys.
// Ecnodes to xdub in base58.
var QuantumDAGDevnetPublic = [4]byte{
	0x03,
	0x8b,
	0x41,
	0xba,
}

// QuantumDAGSimnetPrivate is the version that is used for
// quantumdag simnet bip32 public extended keys.
// Ecnodes to ksrv in base58.
var QuantumDAGSimnetPrivate = [4]byte{
	0x03,
	0x90,
	0x42,
	0x42,
}

// QuantumDAGSimnetPublic is the version that is used for
// quantumdag simnet bip32 public extended keys.
// Ecnodes to xsub in base58.
var QuantumDAGSimnetPublic = [4]byte{
	0x03,
	0x90,
	0x46,
	0x7d,
}

func toPublicVersion(version [4]byte) ([4]byte, error) {
	switch version {
	case BitcoinMainnetPrivate:
		return BitcoinMainnetPublic, nil
	case QuantumDAGMainnetPrivate:
		return QuantumDAGMainnetPublic, nil
	case QuantumDAGTestnetPrivate:
		return QuantumDAGTestnetPublic, nil
	case QuantumDAGDevnetPrivate:
		return QuantumDAGDevnetPublic, nil
	case QuantumDAGSimnetPrivate:
		return QuantumDAGSimnetPublic, nil
	}

	return [4]byte{}, errors.Errorf("unknown version %x", version)
}

func isPrivateVersion(version [4]byte) bool {
	switch version {
	case BitcoinMainnetPrivate:
		return true
	case QuantumDAGMainnetPrivate:
		return true
	case QuantumDAGTestnetPrivate:
		return true
	case QuantumDAGDevnetPrivate:
		return true
	case QuantumDAGSimnetPrivate:
		return true
	}

	return false
}
