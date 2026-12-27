package main

import (
	"fmt"
	"strings"

	"github.com/QuantumDAG/QDAG/v2/cmd/qdagwallet/daemon/pb"
)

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
