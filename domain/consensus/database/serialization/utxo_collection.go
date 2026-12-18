package serialization

import (
	"github.com/QuantumDAG/QDAG/v2/domain/consensus/model/externalapi"
	"github.com/QuantumDAG/QDAG/v2/domain/consensus/utils/utxo"
	"github.com/QuantumDAG/QDAG/v2/util/memory"
)

func utxoCollectionToDBUTXOCollection(utxoCollection externalapi.UTXOCollection, buffer *memory.Block[*DbUtxoCollectionItem]) ([]*DbUtxoCollectionItem, *memory.Block[*DbUtxoCollectionItem], error) {
	count := utxoCollection.Len()
	if buffer == nil || cap(buffer.Slice()) < count {
		var err error
		buffer, err = memory.Realloc(buffer, count)
		if err != nil {
			return nil, buffer, err
		}
	}
	items := buffer.Slice()[:0]

	// buffer is off-heap, so the garbage collector does not see the item pointers stored in it. An
	// item nothing else referenced could be freed before the caller marshalled the diff, which then
	// read another object's memory into the database or crashed in MarshalVT. The items are therefore
	// allocated together in one Go slice that buffer retains: one allocation, and one Retain, for the
	// whole collection.
	backing := make([]DbUtxoCollectionItem, count)
	buffer.Retain(backing)

	utxoIterator := utxoCollection.Iterator()
	defer utxoIterator.Close()
	for ok := utxoIterator.First(); ok; ok = utxoIterator.Next() {
		outpoint, entry, err := utxoIterator.Get()
		if err != nil {
			return nil, buffer, err
		}

		var item *DbUtxoCollectionItem
		if len(items) < len(backing) {
			item = &backing[len(items)]
		} else {
			// The iterator yielded more than Len reported. A reused buffer can have room left past
			// count, so append may still write this pointer into buffer rather than move items onto
			// the Go heap: retain it like the rest.
			item = &DbUtxoCollectionItem{}
			buffer.Retain(item)
		}
		item.Outpoint = DomainOutpointToDbOutpoint(outpoint)
		item.UtxoEntry = UTXOEntryToDBUTXOEntry(entry)
		items = append(items, item)
	}

	return items, buffer, nil
}

func dbUTXOCollectionToUTXOCollection(items []*DbUtxoCollectionItem) (externalapi.UTXOCollection, error) {
	utxoMap := make(map[externalapi.DomainOutpoint]externalapi.UTXOEntry, len(items))
	for _, item := range items {
		outpoint, err := DbOutpointToDomainOutpoint(item.Outpoint)
		if err != nil {
			return nil, err
		}
		utxoEntry, err := DBUTXOEntryToUTXOEntry(item.UtxoEntry)
		if err != nil {
			return nil, err
		}
		utxoMap[*outpoint] = utxoEntry
	}
	return utxo.NewUTXOCollection(utxoMap), nil
}
