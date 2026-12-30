package integration

import (
	"bufio"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/QuantumDAG/QDAG/v2/app/appmessage"
	"github.com/QuantumDAG/QDAG/v2/cmd/qdagexplorer/explorer"
	"github.com/QuantumDAG/QDAG/v2/domain/consensus/model/externalapi"
	"github.com/QuantumDAG/QDAG/v2/domain/consensus/utils/consensushashing"
	"github.com/QuantumDAG/QDAG/v2/domain/dagconfig"
	"golang.org/x/net/websocket"
)

type explorerHarness struct {
	t      *testing.T
	server *httptest.Server
}

// startExplorer runs an explorer on a node. An empty dataDir keeps its index in memory.
func startExplorer(t *testing.T, node *appHarness, dataDir string) (*explorerHarness, func()) {
	e, err := explorer.New(&explorer.Config{
		Params: node.config.ActiveNetParams, DataDir: dataDir, NodeAddress: node.rpcAddress, NodeConnections: 2,
		AllowUnsyncedNode: true, Tags: map[string]string{miningAddress1: "First miner"},
	})
	if err != nil {
		t.Fatalf("explorer.New: %+v", err)
	}
	e.Start()
	server := httptest.NewServer(e.Handler())
	return &explorerHarness{t: t, server: server}, func() {
		e.Interrupt()
		server.CloseClientConnections()
		server.Close()
		if err := e.Stop(); err != nil {
			t.Errorf("explorer.Stop: %+v", err)
		}
	}
}

func (h *explorerHarness) fetch(path string) (int, string) {
	h.t.Helper()
	response, err := http.Get(h.server.URL + path)
	if err != nil {
		h.t.Fatalf("GET %s: %s", path, err)
	}
	defer response.Body.Close()
	body, err := io.ReadAll(response.Body)
	if err != nil {
		h.t.Fatalf("GET %s: %s", path, err)
	}
	return response.StatusCode, string(body)
}

func (h *explorerHarness) get(path string, into any) {
	h.t.Helper()
	status, body := h.fetch(path)
	if status != http.StatusOK {
		h.t.Fatalf("GET %s: %d %s", path, status, body)
	}
	if err := json.Unmarshal([]byte(body), into); err != nil {
		h.t.Fatalf("GET %s: %s in %s", path, err, body)
	}
}

type explorerBlock struct {
	Hash         string `json:"hash"`
	IsChainBlock bool   `json:"isChainBlock"`
}

// waitForChainBlock waits until a block is the last one of the chain the explorer has applied.
func (h *explorerHarness) waitForChainBlock(hash string) {
	h.t.Helper()
	var status int
	var body string
	for deadline := time.Now().Add(defaultTimeout); time.Now().Before(deadline); time.Sleep(20 * time.Millisecond) {
		status, body = h.fetch("/blocks/" + hash)
		var block struct {
			VerboseData explorerBlock
		}
		if status == http.StatusOK && json.Unmarshal([]byte(body), &block) == nil && block.VerboseData.IsChainBlock {
			return
		}
	}
	_, overview := h.fetch("/info/overview")
	h.t.Fatalf("the explorer did not get to %s: %d %s\n%s", hash, status, body, overview)
}

// nodeCoins is the coins of an address by outpoint, as the node's own index has them.
func nodeCoins(t *testing.T, node *appHarness, address string) map[string]uint64 {
	t.Helper()
	response, err := node.rpcClient.GetUTXOsByAddresses([]string{address}, 0)
	if err != nil {
		t.Fatalf("GetUTXOsByAddresses: %+v", err)
	}
	coins := make(map[string]uint64)
	for _, entry := range response.Entries {
		coins[fmt.Sprintf("%s:%d", entry.Outpoint.TransactionID, entry.Outpoint.Index)] = entry.UTXOEntry.Amount
	}
	return coins
}

func (h *explorerHarness) coins(address string) map[string]uint64 {
	h.t.Helper()
	var utxos []struct {
		Outpoint struct {
			TransactionID string `json:"transactionId"`
			Index         uint32 `json:"index"`
		} `json:"outpoint"`
		Entry struct {
			Amount string `json:"amount"`
		} `json:"utxoEntry"`
	}
	h.get("/addresses/"+address+"/utxos", &utxos)
	coins := make(map[string]uint64)
	for _, utxo := range utxos {
		var amount uint64
		if _, err := fmt.Sscan(utxo.Entry.Amount, &amount); err != nil {
			h.t.Fatalf("amount %q: %s", utxo.Entry.Amount, err)
		}
		coins[fmt.Sprintf("%s:%d", utxo.Outpoint.TransactionID, utxo.Outpoint.Index)] = amount
	}
	return coins
}

// checkAgainstNode mines a block on what the node has now and compares every address's coins with the node's. The
// explorer's index ends at the last chain block, so it has what the node's had just before that block.
func (h *explorerHarness) checkAgainstNode(node *appHarness, mine func() *externalapi.DomainBlock) {
	h.t.Helper()
	waitForUTXOIndex(h.t, node)
	addresses := []string{miningAddress1, miningAddress2, miningAddress3}
	expected := make(map[string]map[string]uint64)
	for _, address := range addresses {
		expected[address] = nodeCoins(h.t, node, address)
	}
	supply, err := node.rpcClient.GetCoinSupply()
	if err != nil {
		h.t.Fatalf("GetCoinSupply: %+v", err)
	}
	h.waitForChainBlock(consensushashing.BlockHash(mine()).String())

	for _, address := range addresses {
		if got := h.coins(address); !reflect.DeepEqual(got, expected[address]) {
			h.t.Fatalf("%s has the coins %v, the node says %v", address, got, expected[address])
		}
		sum := uint64(0)
		for _, amount := range expected[address] {
			sum += amount
		}
		var balance struct {
			Balance uint64 `json:"balance"`
		}
		h.get("/addresses/"+address+"/balance", &balance)
		if balance.Balance != sum {
			h.t.Fatalf("%s has %d, its coins are %d", address, balance.Balance, sum)
		}
	}
	var coinSupply struct {
		Circulating string `json:"circulatingSupply"`
	}
	h.get("/info/coinsupply", &coinSupply)
	if coinSupply.Circulating != fmt.Sprint(supply.CirculatingSompi) {
		h.t.Fatalf("the supply is %s, the node says %d", coinSupply.Circulating, supply.CirculatingSompi)
	}
}

func waitForSameTip(t *testing.T, a, b *appHarness) {
	t.Helper()
	for deadline := time.Now().Add(defaultTimeout); time.Now().Before(deadline); time.Sleep(20 * time.Millisecond) {
		first, err := a.rpcClient.GetSelectedTipHash()
		if err != nil {
			t.Fatalf("GetSelectedTipHash: %+v", err)
		}
		second, err := b.rpcClient.GetSelectedTipHash()
		if err != nil {
			t.Fatalf("GetSelectedTipHash: %+v", err)
		}
		// The initial block download can end a moment after its last block is in
		_, errA := a.rpcClient.GetBlockTemplate(a.miningAddress, "")
		_, errB := b.rpcClient.GetBlockTemplate(b.miningAddress, "")
		if first.SelectedTipHash == second.SelectedTipHash && errA == nil && errB == nil {
			return
		}
	}
	t.Fatalf("the nodes did not agree on a tip")
}

// TestExplorer runs the explorer on a node, through transactions and a reorganization, and compares its balances
// with the node's own index.
func TestExplorer(t *testing.T) {
	harnesses, teardown := setupHarnesses(t, []*harnessParams{
		{
			p2pAddress: p2pAddress1, rpcAddress: rpcAddress1, utxoIndex: true,
			miningAddress: miningAddress1, miningAddressPrivateKey: miningAddress1PrivateKey,
		},
		{
			p2pAddress: p2pAddress2, rpcAddress: rpcAddress2,
			miningAddress: miningAddress2, miningAddressPrivateKey: miningAddress2PrivateKey,
		},
	})
	defer teardown()
	node, other := harnesses[0], harnesses[1]
	h, stop := startExplorer(t, node, "")
	defer stop()

	live, err := http.Get(h.server.URL + "/live")
	if err != nil {
		t.Fatalf("GET /live: %s", err)
	}
	defer live.Body.Close()
	seen := make(chan string, 1000)
	spawn("TestExplorer.live", func() {
		for scanner := bufio.NewScanner(live.Body); scanner.Scan(); {
			if name, ok := strings.CutPrefix(scanner.Text(), "event: "); ok {
				select {
				case seen <- name:
				default:
				}
			}
		}
	})

	// The other node's chain, which is going to win
	const orphaned, winning = 15, 25
	for range winning {
		mineNextBlock(t, other)
	}
	var first *externalapi.DomainBlock
	for range orphaned {
		block := mineNextBlock(t, node)
		if first == nil {
			first = block
		}
	}
	h.checkAgainstNode(node, func() *externalapi.DomainBlock { return mineNextBlock(t, node) })

	missing := map[string]bool{"block": true, "chain": true, "overview": true}
	for timeout := time.After(defaultTimeout); len(missing) > 0; {
		select {
		case name := <-seen:
			delete(missing, name)
		case <-timeout:
			t.Fatalf("no events %v", missing)
		}
	}

	// A transaction, first in the mempool
	utxos, err := node.rpcClient.GetUTXOsByAddresses([]string{miningAddress1}, 0)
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
	if _, err := node.rpcClient.SubmitTransaction(transaction, transactionID, false); err != nil {
		t.Fatalf("SubmitTransaction: %+v", err)
	}
	type transactionAnswer struct {
		ID          string   `json:"transaction_id"`
		IsAccepted  bool     `json:"is_accepted"`
		IsInMempool bool     `json:"is_in_mempool"`
		Blocks      []string `json:"block_hash"`
		Fee         uint64   `json:"fee"`
		Inputs      []struct {
			Address string `json:"previous_outpoint_address"`
			Amount  uint64 `json:"previous_outpoint_amount"`
		} `json:"inputs"`
	}
	path := "/transactions/" + transactionID + "?resolve_previous_outpoints=light"
	var waiting transactionAnswer
	h.get(path, &waiting)
	if waiting.ID != transactionID || waiting.IsAccepted || !waiting.IsInMempool {
		t.Errorf("the waiting transaction is %+v", waiting)
	}
	// The index leaves the signature out once the transaction is accepted, and then the node still has it
	requireValidScript := func() {
		t.Helper()
		var analysis struct {
			Scripts []json.RawMessage `json:"scripts"`
			Steps   []json.RawMessage `json:"steps"`
			Result  struct {
				Status, Message string
			} `json:"result"`
		}
		h.get("/transactions/"+transactionID+"/inputs/0/script", &analysis)
		if analysis.Result.Status != "valid" || len(analysis.Scripts) != 2 || len(analysis.Steps) != 3 {
			t.Errorf("the input's scripts are told as %+v", analysis)
		}
	}
	requireValidScript()
	var pending []json.RawMessage
	h.get("/addresses/"+miningAddress1+"/pending", &pending)
	if len(pending) != 1 {
		t.Errorf("%d transactions are pending", len(pending))
	}

	mineNextBlock(t, node)
	h.checkAgainstNode(node, func() *externalapi.DomainBlock { return mineNextBlock(t, node) })
	var accepted transactionAnswer
	h.get(path, &accepted)
	if !accepted.IsAccepted || accepted.IsInMempool || len(accepted.Blocks) != 1 || accepted.Fee != 1000 ||
		len(accepted.Inputs) != 1 || accepted.Inputs[0].Address != miningAddress1 || accepted.Inputs[0].Amount != oldest.UTXOEntry.Amount {
		t.Errorf("the accepted transaction is %+v", accepted)
	}
	requireValidScript()
	type latestAnswer struct {
		Transactions []struct {
			ID         string `json:"transaction_id"`
			IsCoinbase bool   `json:"is_coinbase"`
		} `json:"transactions"`
	}
	var all, payments latestAnswer
	h.get("/transactions/latest", &all)
	rewards, others := 0, 0
	for _, transaction := range all.Transactions {
		if transaction.IsCoinbase {
			rewards++
		} else {
			others++
		}
	}
	if rewards == 0 || others != 1 {
		t.Errorf("the latest transactions have %d mining rewards and %d payments", rewards, others)
	}
	h.get("/transactions/latest?coinbases=false", &payments)
	if len(payments.Transactions) != 1 || payments.Transactions[0].ID != transactionID || payments.Transactions[0].IsCoinbase {
		t.Errorf("the latest payments are %+v", payments)
	}

	for query, kind := range map[string]string{
		transactionID: "transaction", consensushashing.BlockHash(first).String(): "block", "3": "block",
		miningAddress1: "address", "first miner": "address", strings.Repeat("0", 64): "", "nothing": "",
	} {
		var found struct{ Type string }
		h.get("/search?q="+strings.ReplaceAll(query, " ", "%20"), &found)
		if found.Type != kind {
			t.Errorf("searching %q finds %q, not %q", query, found.Type, kind)
		}
	}
	testExplorerSocket(t, h)

	// Every endpoint without required parameters has to answer
	var version struct{ Endpoints []string }
	h.get("/info/version", &version)
	replacer := strings.NewReplacer("{address}", miningAddress1, "{id}", transactionID, "{index}", "0", "{hash}", consensushashing.BlockHash(first).String())
	for _, endpoint := range version.Endpoints {
		method, path, _ := strings.Cut(endpoint, " ")
		if method != http.MethodGet {
			continue
		}
		expected := http.StatusOK
		switch path {
		case "/info/price", "/info/marketcap":
			expected = http.StatusNotFound
		case "/search":
			path += "?q=x"
		case "/blocks", "/info/get-vscp-from-block":
			path += "?lowHash=" + consensushashing.BlockHash(first).String() + "&startHash=" + consensushashing.BlockHash(first).String() +
				"&includeBlocks=true&includeTransactions=true"
		case "/blocks-from-bluescore":
			path += "?blueScore=3&includeTransactions=true"
		case "/blocks-range", "/blocks-range-lightweight":
			path += "?fromBlueScore=0&toBlueScore=10"
		}
		status, body := h.fetch(replacer.Replace(path))
		if status != expected || body == "" {
			t.Errorf("GET %s: %d %s", path, status, body)
		}
	}
	for path, expected := range map[string]int{
		"/blocks/xyz": 400, "/blocks/" + strings.Repeat("1", 64): 404, "/transactions/" + strings.Repeat("1", 64): 404,
		"/addresses/nonsense/balance": 400, "/blocks-range?fromBlueScore=5&toBlueScore=1": 400, "/openapi.json": 200, "/": 200,
		"/nothing": 404,
	} {
		if status, body := h.fetch(path); status != expected {
			t.Errorf("GET %s: %d %s", path, status, body)
		}
	}

	// The reorganization: the first node's blocks leave the chain, and the transaction with them unless it is merged
	var chainBefore []explorerBlock
	h.get("/blocks/latest", &chainBefore)
	connect(t, node, other)
	waitForSameTip(t, node, other)
	for range 5 {
		mineNextBlock(t, other)
		waitForSameTip(t, node, other)
		mineNextBlock(t, node)
		waitForSameTip(t, node, other)
	}
	h.checkAgainstNode(node, func() *externalapi.DomainBlock { return mineNextBlock(t, node) })
	stillInChain := 0
	for _, block := range chainBefore {
		var answer struct {
			VerboseData explorerBlock
		}
		if status, body := h.fetch("/blocks/" + block.Hash); status == http.StatusOK {
			if err := json.Unmarshal([]byte(body), &answer); err != nil {
				t.Fatal(err)
			}
			if answer.VerboseData.IsChainBlock {
				stillInChain++
			}
		}
	}
	t.Logf("%d of %d blocks stayed in the chain", stillInChain, len(chainBefore))

	// An explorer that starts now ends up with the same
	late, stopLate := startExplorer(t, node, "")
	defer stopLate()
	late.checkAgainstNode(node, func() *externalapi.DomainBlock { return mineNextBlock(t, node) })
	for _, path := range []string{"/addresses/balances/csv/paged?items_per_page=20", "/addresses/" + miningAddress1 + "/history?limit=500", "/info/stats?step=hour"} {
		h.waitForChainBlock(tipOf(late))
		if _, a := h.fetch(path); a != "" {
			if _, b := late.fetch(path); a != b {
				t.Errorf("GET %s differs:\n%s\n%s", path, a, b)
			}
		}
	}
}

func tipOf(h *explorerHarness) string {
	h.t.Helper()
	var blocks []explorerBlock
	h.get("/blocks/latest", &blocks)
	for _, block := range blocks {
		if block.IsChainBlock {
			return block.Hash
		}
	}
	h.t.Fatalf("there is no chain block")
	return ""
}

// testExplorerSocket connects the way socket.io-client does: it polls, and changes to a WebSocket.
func testExplorerSocket(t *testing.T, h *explorerHarness) {
	path := "/ws/socket.io/?EIO=4&transport="
	status, body := h.fetch(path + "polling")
	var opened struct{ SID string }
	if status != http.StatusOK || !strings.HasPrefix(body, "0") || json.Unmarshal([]byte(body[1:]), &opened) != nil {
		t.Fatalf("the handshake is %d %s", status, body)
	}
	session := "&sid=" + opened.SID
	response, err := http.Post(h.server.URL+path+"polling"+session, "text/plain", strings.NewReader("40"))
	if err != nil {
		t.Fatal(err)
	}
	response.Body.Close()
	if status, body = h.fetch(path + "polling" + session); !strings.HasPrefix(body, `40{"sid"`) {
		t.Fatalf("the connection is %d %s", status, body)
	}

	address := strings.Replace(h.server.URL, "http", "ws", 1) + path + "websocket" + session
	socket, err := websocket.Dial(address, "", "http://another.site")
	if err != nil {
		t.Fatal(err)
	}
	defer socket.Close()
	_ = socket.SetDeadline(time.Now().Add(defaultTimeout))
	send := func(packet string) {
		if err := websocket.Message.Send(socket, packet); err != nil {
			t.Fatal(err)
		}
	}
	receive := func(prefix string) string {
		for {
			var packet string
			if err := websocket.Message.Receive(socket, &packet); err != nil {
				t.Fatalf("waiting for %s: %s", prefix, err)
			}
			if strings.HasPrefix(packet, prefix) {
				return packet
			}
		}
	}
	send("2probe")
	receive("3probe")
	send("5")
	for _, room := range []string{"coinsupply", "blockdag", "bluescore"} {
		send(`42["join-room","` + room + `"]`)
		receive(`42["` + room + `",{`)
	}
	send(`42["last-blocks",""]`)
	if blocks := receive(`42["last-blocks",[`); strings.Count(blocks, "block_hash") != 10 {
		t.Errorf("the last blocks are %s", blocks)
	}
	if status, body = h.fetch(path + "polling&sid=wrong"); status != http.StatusBadRequest {
		t.Errorf("a wrong session gets %d %s", status, body)
	}
}

// TestExplorerPrunedNode starts an explorer on a node that has pruned its first blocks, and stops it until the node
// has pruned the blocks it needs next. Balances have to be right all the same.
func TestExplorerPrunedNode(t *testing.T) {
	params := dagconfig.SimnetParams
	// As in TestIBDWithPruning: a pruning depth of 6 blocks
	params.TargetTimePerBlock = time.Minute
	params.FinalityDuration = 2 * params.TargetTimePerBlock
	params.K, params.PruningMultiplier, params.PruningProofM = 0, 1, 20
	node, teardown := setupHarness(t, &harnessParams{
		p2pAddress: p2pAddress1, rpcAddress: rpcAddress1, utxoIndex: true,
		miningAddress: miningAddress1, miningAddressPrivateKey: miningAddress1PrivateKey, overrideDAGParams: &params,
	})
	defer teardown()
	random := newMiningRand()
	mine := func() *externalapi.DomainBlock { return mineNextBlockWithMockTimestamps(t, node, random) }
	mineMany := func() {
		for range 40 {
			mine()
		}
		waitForServedPruningPointUTXOSet(t, node)
	}
	type overview struct {
		Index struct {
			HistoryStart int64
			Gaps         []struct{ FromBlock, ToBlock string }
		}
	}

	mineMany()
	dataDir := randomDirectory(t)
	h, stop := startExplorer(t, node, dataDir)
	h.checkAgainstNode(node, mine)
	h.checkAgainstNode(node, mine)
	var before overview
	h.get("/info/overview", &before)
	if len(before.Index.Gaps) != 1 || before.Index.Gaps[0].FromBlock != "" || before.Index.HistoryStart == 0 {
		t.Errorf("the history before the pruning point is missing, but the index says %+v", before.Index)
	}
	last := tipOf(h)
	stop()

	// Off for a few blocks: nothing is missed
	mine()
	mine()
	h, stop = startExplorer(t, node, dataDir)
	h.checkAgainstNode(node, mine)
	var after overview
	h.get("/info/overview", &after)
	if !reflect.DeepEqual(after, before) {
		t.Errorf("a short stop left a gap: %+v", after.Index)
	}
	stop()

	// Off for longer than the node keeps blocks
	mineMany()
	h, stop = startExplorer(t, node, dataDir)
	defer stop()
	h.checkAgainstNode(node, mine)
	h.get("/info/overview", &after)
	if len(after.Index.Gaps) != 2 || after.Index.Gaps[1].FromBlock == "" {
		t.Errorf("a long stop did not leave a gap: %+v", after.Index)
	}
	if status, body := h.fetch("/blocks/" + last); status != http.StatusOK {
		t.Errorf("the block %s from before the gap is gone: %d %s", last, status, body)
	}
}
