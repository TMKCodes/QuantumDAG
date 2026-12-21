package serialization

import (
	"github.com/QuantumDAG/QDAG/v2/domain/consensus/model/externalapi"
	"github.com/pkg/errors"
)

// DomainAcceptanceDataToDbAcceptanceData converts model.AcceptanceData to DbAcceptanceData, without the
// transactions. Acceptance data has one entry for every transaction of each merged block, in the
// block's order, so the merged block's stored body already holds them:
// DbAcceptanceDataToDomainAcceptanceData takes them from there. Storing them here as well kept every
// transaction on disk twice, about 3.7 KB of ML-DSA-44 signature and public key per input.
func DomainAcceptanceDataToDbAcceptanceData(domainAcceptanceData externalapi.AcceptanceData) *DbAcceptanceData {
	dbBlockAcceptanceData := make([]*DbBlockAcceptanceData, len(domainAcceptanceData))
	for i, blockAcceptanceData := range domainAcceptanceData {
		dbTransactionAcceptanceData := make([]*DbTransactionAcceptanceData,
			len(blockAcceptanceData.TransactionAcceptanceData))

		for j, transactionAcceptanceData := range blockAcceptanceData.TransactionAcceptanceData {
			dbTransactionInputUTXOEntries := make([]*DbUtxoEntry, len(transactionAcceptanceData.TransactionInputUTXOEntries))
			for k, transactionInputUTXOEntry := range transactionAcceptanceData.TransactionInputUTXOEntries {
				dbTransactionInputUTXOEntries[k] = acceptedInputUTXOEntryToDB(transactionInputUTXOEntry)
			}

			dbTransactionAcceptanceData[j] = &DbTransactionAcceptanceData{
				Fee:                         transactionAcceptanceData.Fee,
				IsAccepted:                  transactionAcceptanceData.IsAccepted,
				TransactionInputUtxoEntries: dbTransactionInputUTXOEntries,
			}
		}

		blockHash := DomainHashToDbHash(blockAcceptanceData.BlockHash)

		dbBlockAcceptanceData[i] = &DbBlockAcceptanceData{
			BlockHash:                 blockHash,
			TransactionAcceptanceData: dbTransactionAcceptanceData,
		}
	}

	return &DbAcceptanceData{
		BlockAcceptanceData: dbBlockAcceptanceData,
	}
}

// DbAcceptanceDataToDomainAcceptanceData converts DbAcceptanceData to model.AcceptanceData.
//
// blockTransactions returns the transactions of a merged block. The result takes them over and writes
// their inputs' UTXO entries, so they must not be shared. Acceptance data written before transactions
// were left out carries its own, and is read from those without calling blockTransactions.
func DbAcceptanceDataToDomainAcceptanceData(dbAcceptanceData *DbAcceptanceData,
	blockTransactions func(blockHash *externalapi.DomainHash) ([]*externalapi.DomainTransaction, error),
) (externalapi.AcceptanceData, error) {
	domainAcceptanceData := make(externalapi.AcceptanceData, len(dbAcceptanceData.BlockAcceptanceData))
	for i, dbBlockAcceptanceData := range dbAcceptanceData.BlockAcceptanceData {
		domainTransactionAcceptanceData := make([]*externalapi.TransactionAcceptanceData,
			len(dbBlockAcceptanceData.TransactionAcceptanceData))

		blockHash, err := DbHashToDomainHash(dbBlockAcceptanceData.BlockHash)
		if err != nil {
			return nil, err
		}
		domainTransactions, err := acceptedBlockTransactions(dbBlockAcceptanceData, blockHash, blockTransactions)
		if err != nil {
			return nil, err
		}

		for j, dbTransactionAcceptanceData := range dbBlockAcceptanceData.TransactionAcceptanceData {
			domainTransaction := domainTransactions[j]
			if inputEntries := len(dbTransactionAcceptanceData.TransactionInputUtxoEntries); inputEntries > len(domainTransaction.Inputs) {
				return nil, errors.Errorf("acceptance data of transaction %d of block %s has %d input UTXO entries for %d inputs",
					j, blockHash, inputEntries, len(domainTransaction.Inputs))
			}

			domainTransactionInputUTXOEntries := make([]externalapi.UTXOEntry, len(dbTransactionAcceptanceData.TransactionInputUtxoEntries))
			for k, transactionInputUTXOEntry := range dbTransactionAcceptanceData.TransactionInputUtxoEntries {
				domainTransactionInputUTXOEntry, err := dbAcceptedInputUTXOEntryToDomain(transactionInputUTXOEntry)
				if err != nil {
					return nil, err
				}
				domainTransactionInputUTXOEntries[k] = domainTransactionInputUTXOEntry

				// For consistency's sake, we fill up the transaction input's
				// UTXOEntry field as well, since that's how the acceptanceData
				// must have arrived when it was originally serialized
				domainTransaction.Inputs[k].UTXOEntry = domainTransactionInputUTXOEntry
			}

			domainTransactionAcceptanceData[j] = &externalapi.TransactionAcceptanceData{
				Transaction:                 domainTransaction,
				Fee:                         dbTransactionAcceptanceData.Fee,
				IsAccepted:                  dbTransactionAcceptanceData.IsAccepted,
				TransactionInputUTXOEntries: domainTransactionInputUTXOEntries,
			}
		}

		domainAcceptanceData[i] = &externalapi.BlockAcceptanceData{
			BlockHash:                 blockHash,
			TransactionAcceptanceData: domainTransactionAcceptanceData,
		}
	}

	return domainAcceptanceData, nil
}

// acceptedBlockTransactions returns the transactions dbBlockAcceptanceData's entries are about, in order.
func acceptedBlockTransactions(dbBlockAcceptanceData *DbBlockAcceptanceData, blockHash *externalapi.DomainHash,
	blockTransactions func(blockHash *externalapi.DomainHash) ([]*externalapi.DomainTransaction, error),
) ([]*externalapi.DomainTransaction, error) {
	entries := dbBlockAcceptanceData.TransactionAcceptanceData
	if len(entries) > 0 && entries[0].Transaction != nil {
		transactions := make([]*externalapi.DomainTransaction, len(entries))
		for i, entry := range entries {
			if entry.Transaction == nil {
				return nil, errors.Errorf("acceptance data of block %s carries some of its transactions, but not %d", blockHash, i)
			}
			var err error
			transactions[i], err = DbTransactionToDomainTransaction(entry.Transaction)
			if err != nil {
				return nil, err
			}
		}
		return transactions, nil
	}

	transactions, err := blockTransactions(blockHash)
	if err != nil {
		return nil, err
	}
	if len(transactions) != len(entries) {
		return nil, errors.Errorf("block %s has %d transactions, but its acceptance data has %d entries",
			blockHash, len(transactions), len(entries))
	}
	return transactions, nil
}

// acceptedInputUTXOEntryToDB converts one input entry of an accepted transaction. The entry is nil
// for an input spending a coin the set does not hold, which a transaction can have when it is accepted
// on a chain whose UTXO set is known to be missing coins. That is stored as an entry with no script
// public key: a real entry always has one, so dbAcceptedInputUTXOEntryToDomain can tell them apart.
func acceptedInputUTXOEntryToDB(entry externalapi.UTXOEntry) *DbUtxoEntry {
	if entry == nil {
		return &DbUtxoEntry{}
	}
	return UTXOEntryToDBUTXOEntry(entry)
}

// dbAcceptedInputUTXOEntryToDomain is the inverse of acceptedInputUTXOEntryToDB.
func dbAcceptedInputUTXOEntryToDomain(dbEntry *DbUtxoEntry) (externalapi.UTXOEntry, error) {
	if dbEntry == nil || dbEntry.ScriptPublicKey == nil {
		return nil, nil
	}
	return DBUTXOEntryToUTXOEntry(dbEntry)
}
