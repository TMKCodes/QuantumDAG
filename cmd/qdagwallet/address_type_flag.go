package main

import (
	"fmt"
	"strings"

	"github.com/QuantumDAG/QDAG/v2/cmd/qdagwallet/daemon/pb"
	"github.com/pkg/errors"
)

// defaultAddressType is what the commands use without --address-type: the strongest post-quantum
// address, so that a Schnorr or ECDSA address is only handed out when it is asked for. The daemon's own
// default, for RPC clients that name no type, stays P2PK.
const defaultAddressType = pb.AddressType_ADDRESS_TYPE_MLDSA87

// requestedAddressType returns the address type to ask the daemon for. includeAll asks for the
// Schnorr or ECDSA forms by itself, so without --address-type it keeps the daemon's default.
func requestedAddressType(flagValue string, includeAll bool) (pb.AddressType, error) {
	addressType, err := parseAddressTypeFlag(flagValue)
	if err != nil {
		return addressType, err
	}
	if addressType == pb.AddressType_ADDRESS_TYPE_UNSPECIFIED && !includeAll {
		return defaultAddressType, nil
	}
	return addressType, nil
}

// explainDefaultAddressType adds to a refused default address type how to ask for another one. A wallet
// can lack ML-DSA-87 keys: an imported one, one from an older version, or a multisig one whose
// cosigners have not exchanged them.
func explainDefaultAddressType(err error, flagValue string) error {
	message := strings.ToLower(err.Error())
	if strings.TrimSpace(flagValue) != "" || !(strings.Contains(message, "ml-dsa") || strings.Contains(message, "mldsa")) {
		return err
	}
	return errors.Wrap(err, "could not create an address of the default type, mldsa87 "+
		"(for a Schnorr or ECDSA address, which a quantum computer could break, pass --address-type p2pk)")
}

func parseAddressTypeFlag(flagValue string) (pb.AddressType, error) {
	value := strings.TrimSpace(strings.ToLower(flagValue))
	if value == "" {
		return pb.AddressType_ADDRESS_TYPE_UNSPECIFIED, nil
	}

	switch value {
	case "p2pkh":
		return pb.AddressType_ADDRESS_TYPE_P2PKH, nil
	case "p2pk":
		return pb.AddressType_ADDRESS_TYPE_P2PK, nil
	case "p2sh":
		return pb.AddressType_ADDRESS_TYPE_P2SH, nil
	case "mldsa44", "mldsa44-p2pkh":
		return pb.AddressType_ADDRESS_TYPE_MLDSA44, nil
	case "mldsa44-p2sh":
		return pb.AddressType_ADDRESS_TYPE_MLDSA44_P2SH, nil
	case "mldsa65", "mldsa65-p2pkh":
		return pb.AddressType_ADDRESS_TYPE_MLDSA65, nil
	case "mldsa65-p2sh":
		return pb.AddressType_ADDRESS_TYPE_MLDSA65_P2SH, nil
	case "mldsa87", "mldsa87-p2pkh":
		return pb.AddressType_ADDRESS_TYPE_MLDSA87, nil
	case "mldsa87-p2sh":
		return pb.AddressType_ADDRESS_TYPE_MLDSA87_P2SH, nil
	default:
		return pb.AddressType_ADDRESS_TYPE_UNSPECIFIED, fmt.Errorf("unknown --address-type %q "+
			"(expected p2pkh, p2pk, p2sh, mldsa44, mldsa65 or mldsa87 (same as mldsa44-p2pkh, mldsa65-p2pkh and mldsa87-p2pkh), "+
			"or mldsa44-p2sh, mldsa65-p2sh or mldsa87-p2sh)", flagValue)
	}
}
