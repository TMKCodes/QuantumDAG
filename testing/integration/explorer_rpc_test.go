package integration

import (
	"testing"
	"time"

	"github.com/QuantumDAG/QDAG/v2/app/appmessage"
	"github.com/QuantumDAG/QDAG/v2/domain/consensus/processes/coinbasemanager"
	"github.com/QuantumDAG/QDAG/v2/domain/consensus/utils/consensushashing"
)

// TestExplorerRPC calls the commands with which a client can show the network without an index of its own, through
// a transaction that is first waiting and then accepted.
func TestExplorerRPC(t *testing.T) {
	node, teardown := setupHarness(t, &harnessParams{
		p2pAddress: p2pAddress1, rpcAddress: rpcAddress1, utxoIndex: true,
		miningAddress: miningAddress1, miningAddressPrivateKey: miningAddress1PrivateKey,
	})
	defer teardown()
	client := node.rpcClient

	infos := make(chan *appmessage.DagInfoChangedNotificationMessage, 1000)
	err := client.RegisterForDagInfoChangedNotifications(func(notification *appmessage.DagInfoChangedNotificationMessage) {
		infos <- notification
	})
	if err != nil {
		t.Fatalf("RegisterForDagInfoChangedNotifications: %+v", err)
	}

	const blocks = 30
	start := time.Now()
	hashes := make(map[string]struct{})
	newest := ""
	for range blocks {
		newest = consensushashing.BlockHash(mineNextBlock(t, node)).String()
		hashes[newest] = struct{}{}
	}

	// The last change is always told, however many came at once.
	notifications := 0
	for timeout := time.After(defaultTimeout); ; {
		var info *appmessage.DagInfoChangedNotificationMessage
		select {
		case info = <-infos:
		case <-timeout:
			t.Fatalf("no notification about the last block")
		}
		notifications++
		if info.DAGInfo.VirtualDAAScore != blocks+1 {
			continue
		}
		supply, err := client.GetCoinSupply()
		if err != nil {
			t.Fatalf("GetCoinSupply: %+v", err)
		}
		if info.VirtualSelectedParentBlueScore != blocks || !info.HasCirculatingSompi || info.CirculatingSompi != supply.CirculatingSompi {
			t.Errorf("the last notification is %+v, the supply is %d", info, supply.CirculatingSompi)
		}
		break
	}
	if most := int(time.Since(start)/time.Second) + 2; notifications > most {
		t.Errorf("%d notifications in %s", notifications, time.Since(start))
	}

	latest, err := client.GetLatestBlocks(10, false)
	if err != nil {
		t.Fatalf("GetLatestBlocks: %+v", err)
	}
	if len(latest.Blocks) != 10 || latest.Blocks[0].VerboseData.Hash != newest || len(latest.Blocks[0].Transactions) != 0 {
		t.Errorf("the latest %d blocks begin with %+v", len(latest.Blocks), latest.Blocks[0].VerboseData)
	}

	seen := 0
	for from := uint64(1); from != 0; {
		page, err := client.GetBlocksByBlueScore(&appmessage.GetBlocksByBlueScoreRequestMessage{
			FromBlueScore: from, ToBlueScore: 100_000, IncludeTransactions: true,
		})
		if err != nil {
			t.Fatalf("GetBlocksByBlueScore: %+v", err)
		}
		for _, block := range page.Blocks {
			if _, ok := hashes[block.VerboseData.Hash]; !ok || len(block.Transactions) == 0 {
				t.Errorf("unexpected block %+v", block.VerboseData)
			}
			seen++
		}
		from = page.NextBlueScore
	}
	if seen != blocks {
		t.Errorf("%d blocks by blue score, want %d", seen, blocks)
	}
	if _, err = client.GetBlocksByBlueScore(&appmessage.GetBlocksByBlueScoreRequestMessage{FromBlueScore: 5, ToBlueScore: 4}); err == nil {
		t.Errorf("a range that ends before it begins was accepted")
	}

	reward, err := client.GetBlockReward()
	if err != nil {
		t.Fatalf("GetBlockReward: %+v", err)
	}
	if reward.VirtualDAAScore != blocks+1 || reward.BlockReward != coinbasemanager.BlockSubsidy(node.config.ActiveNetParams, blocks+1) ||
		reward.NextRewardDAAScore <= reward.VirtualDAAScore || reward.NextRewardTimestamp <= time.Now().UnixMilli() {
		t.Errorf("the reward is %+v", reward)
	}

	// Pages of one entry have to add up to the whole.
	balance, err := client.GetBalanceByAddress(miningAddress1)
	if err != nil {
		t.Fatalf("GetBalanceByAddress: %+v", err)
	}
	total, ofTypes, isListed := uint64(0), uint64(0), false
	for offset := uint32(0); ; offset++ {
		page, err := client.GetAddressBalances(offset, 1)
		if err != nil {
			t.Fatalf("GetAddressBalances: %+v", err)
		}
		if len(page.Entries) == 0 {
			for _, summary := range page.Types {
				ofTypes += summary.Balance
			}
			if uint64(offset) != page.AddressCount || total != page.CirculatingSompi || ofTypes != total {
				t.Errorf("%d addresses with %d (by type %d), want %d with %d", offset, total, ofTypes, page.AddressCount, page.CirculatingSompi)
			}
			break
		}
		total += page.Entries[0].Balance
		if page.Entries[0].Address == miningAddress1 {
			isListed = page.Entries[0].Balance == balance.Balance && page.Entries[0].UTXOCount > 0
		}
	}
	if !isListed {
		t.Errorf("the miner is not listed with a balance of %d", balance.Balance)
	}

	// A transaction, first in the mempool
	utxos, err := client.GetUTXOsByAddresses([]string{miningAddress1}, 0)
	if err != nil {
		t.Fatalf("GetUTXOsByAddresses: %+v", err)
	}
	var oldest *appmessage.UTXOsByAddressesEntry
	for _, entry := range utxos.Entries {
		if oldest == nil || entry.UTXOEntry.BlockDAAScore < oldest.UTXOEntry.BlockDAAScore {
			oldest = entry
		}
	}
	transaction, transactionID := buildTransactionForUTXOIndexTest(t, oldest)
	if _, err := client.SubmitTransaction(transaction, transactionID, false); err != nil {
		t.Fatalf("SubmitTransaction: %+v", err)
	}
	find := func(request *appmessage.GetTransactionsRequestMessage) []*appmessage.RPCTransactionEntry {
		t.Helper()
		var entries []*appmessage.RPCTransactionEntry
		for {
			page, err := client.GetTransactions(request)
			if err != nil {
				t.Fatalf("GetTransactions: %+v", err)
			}
			entries = append(entries, page.Entries...)
			if page.NextStartHash == "" {
				return entries
			}
			next := *request
			next.StartHash = page.NextStartHash
			request = &next
		}
	}
	checkCoin := func(entry *appmessage.RPCTransactionEntry) {
		t.Helper()
		if entry.Fee != 1000 || len(entry.SpentCoins) != 1 || entry.SpentCoins[0].Address != miningAddress1 ||
			entry.SpentCoins[0].UTXOEntry.Amount != oldest.UTXOEntry.Amount || entry.Transaction.VerboseData.TransactionID != transactionID {
			t.Errorf("the transaction is %+v", entry)
		}
	}
	byID := &appmessage.GetTransactionsRequestMessage{TransactionIDs: []string{transactionID}}
	waiting := find(byID)
	if len(waiting) != 1 || !waiting[0].IsInMempool || waiting[0].AcceptingBlockHash != "" {
		t.Fatalf("the waiting transaction is %+v", waiting)
	}
	checkCoin(waiting[0])

	carrier := consensushashing.BlockHash(mineNextBlock(t, node)).String()
	accepting := consensushashing.BlockHash(mineNextBlock(t, node)).String()
	mineNextBlock(t, node)
	for _, request := range []*appmessage.GetTransactionsRequestMessage{
		byID, {Addresses: []string{miningAddress1}, ExcludeCoinbases: true}, {ExcludeCoinbases: true, Limit: 1},
	} {
		accepted := find(request)
		if len(accepted) != 1 {
			t.Fatalf("%+v found %d transactions", request, len(accepted))
		}
		checkCoin(accepted[0])
		if accepted[0].IsInMempool || accepted[0].IsCoinbase || accepted[0].Transaction.VerboseData.BlockHash != carrier ||
			accepted[0].AcceptingBlockHash != accepting || accepted[0].Confirmations != 2 {
			t.Errorf("the accepted transaction is %+v", accepted[0])
		}
	}
	all := find(&appmessage.GetTransactionsRequestMessage{Limit: 3})
	ofMiner := find(&appmessage.GetTransactionsRequestMessage{Addresses: []string{miningAddress1}})
	// Each chain block accepted the coinbase of the one before, down to genesis's, which the miner has no part in.
	if len(all) != blocks+3+1 || len(ofMiner) == 0 || len(ofMiner) >= len(all) {
		t.Errorf("%d transactions, %d of the miner", len(all), len(ofMiner))
	}
	if _, err := client.GetTransactions(&appmessage.GetTransactionsRequestMessage{Addresses: []string{"nonsense"}}); err == nil {
		t.Errorf("a wrong address was accepted")
	}
}
