package libqdagwallet

import (
	"encoding/binary"
	"encoding/hex"
	"math"

	"github.com/QuantumDAG/QDAG/v2/app/appmessage"
	"github.com/QuantumDAG/QDAG/v2/cmd/qdagwallet/daemon/pb"
	"github.com/QuantumDAG/QDAG/v2/domain/consensus/model/externalapi"
	"github.com/QuantumDAG/QDAG/v2/domain/consensus/utils/transactionid"
	"github.com/QuantumDAG/QDAG/v2/domain/consensus/utils/utxo"
	"github.com/pkg/errors"
)

func checkedVersionUint16(version uint32) uint16 {
	var versionBytes [4]byte
	binary.BigEndian.PutUint32(versionBytes[:], version)
	return binary.BigEndian.Uint16(versionBytes[2:])
}

// QdagwalletdUTXOsTolibqdagwalletUTXOs converts a  []*pb.UtxosByAddressesEntry to a []*libqdagwallet.UTXO
func QdagwalletdUTXOsTolibqdagwalletUTXOs(qdagwalletdUtxoEntires []*pb.UtxosByAddressesEntry) ([]*UTXO, error) {
	UTXOs := make([]*UTXO, len(qdagwalletdUtxoEntires))
	for i, entry := range qdagwalletdUtxoEntires {
		script, err := hex.DecodeString(entry.UtxoEntry.ScriptPublicKey.ScriptPublicKey)
		if err != nil {
			return nil, err
		}
		transactionID, err := transactionid.FromString(entry.Outpoint.TransactionId)
		if err != nil {
			return nil, err
		}
		if entry.UtxoEntry.ScriptPublicKey.Version > math.MaxUint16 {
			return nil, errors.Errorf("script public key version %d exceeds uint16", entry.UtxoEntry.ScriptPublicKey.Version)
		}
		UTXOs[i] = &UTXO{
			UTXOEntry: utxo.NewUTXOEntry(
				entry.UtxoEntry.Amount,
				&externalapi.ScriptPublicKey{
					Script:  script,
					Version: checkedVersionUint16(entry.UtxoEntry.ScriptPublicKey.Version),
				},
				entry.UtxoEntry.IsCoinbase,
				entry.UtxoEntry.BlockDaaScore,
			),
			Outpoint: &externalapi.DomainOutpoint{
				TransactionID: *transactionID,
				Index:         entry.Outpoint.Index,
			},
		}
	}
	return UTXOs, nil
}

// AppMessageUTXOToQdagwalletdUTXO converts an appmessage.UTXOsByAddressesEntry to a  pb.UtxosByAddressesEntry
func AppMessageUTXOToQdagwalletdUTXO(appUTXOsByAddressesEntry *appmessage.UTXOsByAddressesEntry) *pb.UtxosByAddressesEntry {
	return &pb.UtxosByAddressesEntry{
		Outpoint: &pb.Outpoint{
			TransactionId: appUTXOsByAddressesEntry.Outpoint.TransactionID,
			Index:         appUTXOsByAddressesEntry.Outpoint.Index,
		},
		UtxoEntry: &pb.UtxoEntry{
			Amount: appUTXOsByAddressesEntry.UTXOEntry.Amount,
			ScriptPublicKey: &pb.ScriptPublicKey{
				Version:         uint32(appUTXOsByAddressesEntry.UTXOEntry.ScriptPublicKey.Version),
				ScriptPublicKey: appUTXOsByAddressesEntry.UTXOEntry.ScriptPublicKey.Script,
			},
			BlockDaaScore: appUTXOsByAddressesEntry.UTXOEntry.BlockDAAScore,
			IsCoinbase:    appUTXOsByAddressesEntry.UTXOEntry.IsCoinbase,
		},
	}
}
