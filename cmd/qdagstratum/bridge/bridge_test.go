package bridge

import (
	"bufio"
	"bytes"
	"encoding/binary"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"math/big"
	"net"
	"strconv"
	"sync"
	"testing"
	"time"

	"github.com/QuantumDAG/QDAG/v2/app/appmessage"
	"github.com/QuantumDAG/QDAG/v2/domain/consensus/model/externalapi"
	"github.com/QuantumDAG/QDAG/v2/domain/consensus/utils/blockheader"
	"github.com/QuantumDAG/QDAG/v2/domain/consensus/utils/consensushashing"
	"github.com/QuantumDAG/QDAG/v2/domain/consensus/utils/constants"
	"github.com/QuantumDAG/QDAG/v2/domain/consensus/utils/pow"
	"github.com/QuantumDAG/QDAG/v2/infrastructure/logger"
	"github.com/QuantumDAG/QDAG/v2/infrastructure/network/rpcclient"
	"github.com/QuantumDAG/QDAG/v2/util"
)

const (
	// easyBits is a target of about 2^255: about every second hash is a block.
	easyBits = 0x207fffff
	// hardBits is a target of about 2^224, network difficulty about 1.
	hardBits = 0x1d00ffff
)

// fakeNode serves one fixed template and records the blocks submitted to it.
type fakeNode struct {
	lock        sync.Mutex
	bits        uint32
	synced      bool
	templateErr error
	submitted   []*externalapi.DomainBlock
	addresses   []string
}

func (n *fakeNode) header() externalapi.BlockHeader {
	parent := externalapi.NewDomainHashFromByteArray(&[externalapi.DomainHashSize]byte{1})
	return blockheader.NewImmutableBlockHeader(
		constants.BlockVersion,
		[]externalapi.BlockLevelParents{{parent}},
		&externalapi.DomainHash{}, &externalapi.DomainHash{}, &externalapi.DomainHash{},
		1_700_000_000_000, n.bits, 0, 10, 10, big.NewInt(1), &externalapi.DomainHash{},
	)
}

func (n *fakeNode) GetBlockTemplate(payAddress, _ string) (*appmessage.GetBlockTemplateResponseMessage, error) {
	n.lock.Lock()
	defer n.lock.Unlock()
	n.addresses = append(n.addresses, payAddress)
	if n.templateErr != nil {
		return nil, n.templateErr
	}
	block := &externalapi.DomainBlock{Header: n.header(), Transactions: []*externalapi.DomainTransaction{}}
	return appmessage.NewGetBlockTemplateResponseMessage(appmessage.DomainBlockToRPCBlock(block), n.synced), nil
}

func (n *fakeNode) SubmitBlock(block *externalapi.DomainBlock, _ string) (appmessage.RejectReason, error) {
	n.lock.Lock()
	defer n.lock.Unlock()
	n.submitted = append(n.submitted, block)
	return appmessage.RejectReasonNone, nil
}

func (n *fakeNode) submittedBlocks() []*externalapi.DomainBlock {
	n.lock.Lock()
	defer n.lock.Unlock()
	return append([]*externalapi.DomainBlock(nil), n.submitted...)
}

var testLogBackend = logger.NewBackend()

func startBridge(t *testing.T, node *fakeNode, mutate func(cfg *Config)) *Bridge {
	t.Helper()
	cfg := Config{
		Listen:          "127.0.0.1:0",
		Prefix:          util.Bech32PrefixQuantumDAG,
		StartDiff:       1,
		VarDiff:         true,
		SharesPerMinute: 20,
		PollInterval:    50 * time.Millisecond,
		Log:             testLogBackend.Logger("STRT"),
	}
	if mutate != nil {
		mutate(&cfg)
	}
	b, err := New(cfg, node)
	if err != nil {
		t.Fatal(err)
	}
	if err := b.Start(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(b.Stop)
	return b
}

func testAddress(t *testing.T, seed byte) string {
	t.Helper()
	publicKey := bytes.Repeat([]byte{seed}, 32)
	address, err := util.NewAddressPublicKey(publicKey, util.Bech32PrefixQuantumDAG)
	if err != nil {
		t.Fatal(err)
	}
	return address.String()
}

func TestIBDTemplateErrorClearsCachedMinerJobs(t *testing.T) {
	node := &fakeNode{bits: easyBits, synced: true, templateErr: rpcclient.ErrNodeIsInIBD}
	b, err := New(Config{
		Prefix:    util.Bech32PrefixQuantumDAG,
		StartDiff: 1,
		Log:       testLogBackend.Logger("STRT"),
	}, node)
	if err != nil {
		t.Fatal(err)
	}

	address := testAddress(t, 1)
	oldJob := &job{id: 7, wallet: address}
	c := &client{bridge: b, wallet: address}
	c.jobs[0] = sentJob{job: oldJob}
	b.wallets[address] = &wallet{
		address: address,
		clients: map[*client]struct{}{c: {}},
		job:     oldJob,
	}
	b.clients[c] = struct{}{}
	b.hasTemplate.Store(true)
	b.synced.Store(true)

	b.refreshWallet(address)

	if !b.inIBD.Load() {
		t.Fatal("expected bridge to enter IBD state")
	}
	if b.hasTemplate.Load() || b.synced.Load() {
		t.Fatal("expected bridge to mark template unavailable while in IBD")
	}
	if b.wallets[address].job != nil {
		t.Fatal("expected wallet's cached job to be cleared")
	}
	if _, ok := c.findJob(oldJob.id); ok {
		t.Fatal("expected miners' cached job to be cleared")
	}
	c.sendJob(oldJob)
	if _, ok := c.findJob(oldJob.id); ok {
		t.Fatal("expected bridge to refuse sending jobs during IBD")
	}
}

// testMiner speaks stratum to the bridge.
type testMiner struct {
	t       *testing.T
	conn    net.Conn
	reader  *bufio.Reader
	nextID  int
	pending []map[string]json.RawMessage
}

func dialMiner(t *testing.T, b *Bridge) *testMiner {
	t.Helper()
	conn, err := net.Dial("tcp", b.Addr().String())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = conn.Close() })
	return &testMiner{t: t, conn: conn, reader: bufio.NewReader(conn)}
}

func (m *testMiner) readMessage(timeout time.Duration) (map[string]json.RawMessage, error) {
	_ = m.conn.SetReadDeadline(time.Now().Add(timeout))
	line, err := m.reader.ReadBytes('\n')
	if err != nil {
		return nil, err
	}
	var message map[string]json.RawMessage
	if err := json.Unmarshal(line, &message); err != nil {
		m.t.Fatalf("malformed message %q: %s", line, err)
	}
	return message, nil
}

// call sends a request and returns the result and error of its response, keeping the notifications
// that arrive before it.
func (m *testMiner) call(method string, params ...any) (json.RawMessage, []any) {
	m.t.Helper()
	m.nextID++
	id := m.nextID
	encoded, _ := json.Marshal(map[string]any{"id": id, "method": method, "params": params})
	if _, err := m.conn.Write(append(encoded, '\n')); err != nil {
		m.t.Fatal(err)
	}
	for {
		message, err := m.readMessage(5 * time.Second)
		if err != nil {
			m.t.Fatalf("no response to %s: %s", method, err)
		}
		if _, ok := message["method"]; ok {
			m.pending = append(m.pending, message)
			continue
		}
		if string(message["id"]) != strconv.Itoa(id) {
			m.t.Fatalf("response id %s, expected %d", message["id"], id)
		}
		var rpcErr []any
		_ = json.Unmarshal(message["error"], &rpcErr)
		return message["result"], rpcErr
	}
}

// waitFor returns the next notification of the given method.
func (m *testMiner) waitFor(method string) map[string]json.RawMessage {
	m.t.Helper()
	for {
		var message map[string]json.RawMessage
		if len(m.pending) > 0 {
			message, m.pending = m.pending[0], m.pending[1:]
		} else {
			var err error
			message, err = m.readMessage(5 * time.Second)
			if err != nil {
				m.t.Fatalf("no %s: %s", method, err)
			}
		}
		var got string
		_ = json.Unmarshal(message["method"], &got)
		if got == method {
			return message
		}
	}
}

func (m *testMiner) login(app, login string) {
	m.t.Helper()
	result, rpcErr := m.call(methodSubscribe, app)
	if rpcErr != nil || string(result) != `[true,"EthereumStratum/1.0.0"]` {
		m.t.Fatalf("subscribe: result %s, error %v", result, rpcErr)
	}
	result, rpcErr = m.call(methodAuthorize, login, "x")
	if rpcErr != nil || string(result) != "true" {
		m.t.Fatalf("authorize: result %s, error %v", result, rpcErr)
	}
}

type notifiedJob struct {
	id         string
	prePowHash [externalapi.DomainHashSize]byte
	timestamp  int64
}

func parseSmallJob(t *testing.T, message map[string]json.RawMessage) notifiedJob {
	t.Helper()
	decoder := json.NewDecoder(bytes.NewReader(message["params"]))
	decoder.UseNumber()
	var params []any
	if err := decoder.Decode(&params); err != nil || len(params) != 3 {
		t.Fatalf("malformed notify params %s", message["params"])
	}
	var job notifiedJob
	job.id = params[0].(string)
	for i, word := range params[1].([]any) {
		value, err := strconv.ParseUint(string(word.(json.Number)), 10, 64)
		if err != nil {
			t.Fatal(err)
		}
		binary.LittleEndian.PutUint64(job.prePowHash[8*i:], value)
	}
	timestamp, err := params[2].(json.Number).Int64()
	if err != nil {
		t.Fatal(err)
	}
	job.timestamp = timestamp
	return job
}

// solve returns a nonce, from start on, whose PoW value meets target, and its PoW hash.
func solve(t *testing.T, state *pow.State, target *big.Int, start uint64) (uint64, *externalapi.DomainHash) {
	t.Helper()
	s := *state
	for nonce := start; nonce < start+1000; nonce++ {
		s.Nonce = nonce
		value, hash := s.CalculateProofOfWorkValue()
		if value.Cmp(target) <= 0 {
			return nonce, hash
		}
	}
	t.Fatalf("no solution in 1000 nonces")
	return 0, nil
}

func errorCode(rpcErr []any) int {
	if len(rpcErr) == 0 {
		return 0
	}
	code, _ := rpcErr[0].(float64)
	return int(code)
}

// TestMineBlockThroughBridge mines with a real stratum session: the job must carry the pre-PoW hash
// the node's PoW code uses, a solving share must reach the node as a block with valid PoW, and
// duplicate, unknown-job and wrong-hash shares must be refused.
func TestMineBlockThroughBridge(t *testing.T) {
	node := &fakeNode{bits: easyBits, synced: true}
	found := make(chan FoundBlock, 2)
	b := startBridge(t, node, func(cfg *Config) { cfg.OnBlockFound = func(block FoundBlock) { found <- block } })
	address := testAddress(t, 7)

	miner := dialMiner(t, b)
	miner.login("hoominer/1.0", address+".rig1")

	setDiff := miner.waitFor(methodSetDifficulty)
	var diffParams []float64
	if err := json.Unmarshal(setDiff["params"], &diffParams); err != nil || len(diffParams) != 1 {
		t.Fatalf("malformed set_difficulty %s", setDiff["params"])
	}
	state := pow.NewState(node.header().ToMutable())
	if networkDiff := targetToDiff(&state.Target); diffParams[0] != networkDiff {
		t.Fatalf("share difficulty %g must be capped at the network difficulty %g", diffParams[0], networkDiff)
	}

	job := parseSmallJob(t, miner.waitFor(methodNotify))
	if job.prePowHash != *state.PrevHeader.ByteArray() {
		t.Fatalf("job pre-PoW hash %x, node's %s", job.prePowHash, &state.PrevHeader)
	}
	if job.timestamp != state.Timestamp {
		t.Fatalf("job timestamp %d, header's %d", job.timestamp, state.Timestamp)
	}
	node.lock.Lock()
	payAddress := node.addresses[0]
	node.lock.Unlock()
	if payAddress != address {
		t.Fatalf("template requested for %s, miner authorized as %s", payAddress, address)
	}

	nonce, powHash := solve(t, state, &state.Target, 0)
	nonceHex := fmt.Sprintf("%016x", nonce)
	if result, rpcErr := miner.call(methodSubmit, address+".rig1", job.id, nonceHex, powHash.String()); rpcErr != nil || string(result) != "true" {
		t.Fatalf("solving share: result %s, error %v", result, rpcErr)
	}
	blocks := node.submittedBlocks()
	if len(blocks) != 1 {
		t.Fatalf("expected one submitted block, got %d", len(blocks))
	}
	if blocks[0].Header.Nonce() != nonce || blocks[0].PoWHash != powHash.String() {
		t.Fatalf("submitted block has nonce %d and PoW hash %s, expected %d and %s",
			blocks[0].Header.Nonce(), blocks[0].PoWHash, nonce, powHash)
	}
	if !pow.CheckProofOfWorkByBits(blocks[0].Header.ToMutable(), blocks[0], false) {
		t.Fatalf("the submitted block fails the node's PoW check")
	}

	if _, rpcErr := miner.call(methodSubmit, address+".rig1", job.id, nonceHex); errorCode(rpcErr) != 22 {
		t.Fatalf("duplicate share: expected error 22, got %v", rpcErr)
	}
	if _, rpcErr := miner.call(methodSubmit, address+".rig1", "999999", "0x01"); errorCode(rpcErr) != 21 {
		t.Fatalf("unknown job: expected error 21, got %v", rpcErr)
	}
	wrongHash := hex.EncodeToString(make([]byte, externalapi.DomainHashSize))
	if _, rpcErr := miner.call(methodSubmit, address+".rig1", job.id, fmt.Sprintf("%x", nonce+5000), wrongHash); errorCode(rpcErr) != 20 {
		t.Fatalf("wrong PoW hash: expected error 20, got %v", rpcErr)
	}

	// A second solution on the same parents is a good share but would be a sibling of our own block.
	nonce2, _ := solve(t, state, &state.Target, nonce+1)
	if result, rpcErr := miner.call(methodSubmit, address+".rig1", job.id, fmt.Sprintf("%x", nonce2)); rpcErr != nil || string(result) != "true" {
		t.Fatalf("second solving share: result %s, error %v", result, rpcErr)
	}
	if blocks := node.submittedBlocks(); len(blocks) != 1 {
		t.Fatalf("a sibling of our own block was submitted: %d blocks", len(blocks))
	}

	// Only the submitted block is reported as found.
	if len(found) != 1 {
		t.Fatalf("expected one found block, got %d", len(found))
	}
	block := <-found
	if !block.Hash.Equal(consensushashing.BlockHash(blocks[0])) || block.DAAScore != blocks[0].Header.DAAScore() ||
		block.Wallet != address || block.Worker != "rig1" || block.Time.IsZero() {
		t.Fatalf("wrong found block %+v", block)
	}
}

// TestLowDifficultyShare pins that a share below the difficulty its job was sent with is refused
// and never reaches the node.
func TestLowDifficultyShare(t *testing.T) {
	node := &fakeNode{bits: hardBits, synced: true}
	b := startBridge(t, node, func(cfg *Config) { cfg.StartDiff = 1e6 })
	address := testAddress(t, 8)

	miner := dialMiner(t, b)
	miner.login("hoominer/1.0", address)
	job := parseSmallJob(t, miner.waitFor(methodNotify))

	// The share target is about 2^224: nonce 1 meets it with probability 2^-32.
	if _, rpcErr := miner.call(methodSubmit, address, job.id, "1"); errorCode(rpcErr) != 23 {
		t.Fatalf("low difficulty share: expected error 23, got %v", rpcErr)
	}
	if blocks := node.submittedBlocks(); len(blocks) != 0 {
		t.Fatalf("expected no blocks, got %d", len(blocks))
	}
}

// TestBigJobFormat pins the single-hex-string job of BzMiner: PRE_POW_HASH || little-endian TIME.
func TestBigJobFormat(t *testing.T) {
	node := &fakeNode{bits: hardBits, synced: true}
	b := startBridge(t, node, nil)
	address := testAddress(t, 9)

	miner := dialMiner(t, b)
	miner.login("BzMiner-v21.0", address+".bz")
	var params []string
	if err := json.Unmarshal(miner.waitFor(methodNotify)["params"], &params); err != nil || len(params) != 2 {
		t.Fatalf("malformed big job")
	}
	state := pow.NewState(node.header().ToMutable())
	var timestamp [8]byte
	binary.LittleEndian.PutUint64(timestamp[:], uint64(state.Timestamp))
	if expected := state.PrevHeader.String() + hex.EncodeToString(timestamp[:]); params[1] != expected {
		t.Fatalf("big job %s, expected %s", params[1], expected)
	}
}

// TestNoJobsWhenNotSynced pins that miners get no work from a node that isn't synced.
func TestNoJobsWhenNotSynced(t *testing.T) {
	node := &fakeNode{bits: hardBits, synced: false}
	b := startBridge(t, node, nil)
	miner := dialMiner(t, b)
	miner.login("hoominer/1.0", testAddress(t, 10))
	if message, err := miner.readMessage(300 * time.Millisecond); err == nil {
		t.Fatalf("expected no work from an unsynced node, got %v", message)
	}
}

// TestInvalidLoginDisconnects pins that a login without a valid address of the network is refused.
func TestInvalidLoginDisconnects(t *testing.T) {
	node := &fakeNode{bits: hardBits, synced: true}
	b := startBridge(t, node, nil)
	miner := dialMiner(t, b)
	if _, rpcErr := miner.call(methodSubscribe, "hoominer/1.0"); rpcErr != nil {
		t.Fatal(rpcErr)
	}
	testnetAddress, err := util.NewAddressPublicKey(bytes.Repeat([]byte{1}, 32), util.Bech32PrefixQuantumDAGTest)
	if err != nil {
		t.Fatal(err)
	}
	if _, rpcErr := miner.call(methodAuthorize, testnetAddress.String()+".rig", "x"); errorCode(rpcErr) != 24 {
		t.Fatalf("expected error 24 for a testnet address on mainnet, got %v", rpcErr)
	}
	if _, err := miner.readMessage(time.Second); err == nil {
		t.Fatalf("expected the bridge to disconnect")
	}
}

func TestParseLogin(t *testing.T) {
	address := testAddress(t, 3)
	withoutPrefix := address[len("quantumdag:"):]
	for _, login := range []string{address + ".rig.7", withoutPrefix + ".rig.7"} {
		gotAddress, worker, err := parseLogin(login, util.Bech32PrefixQuantumDAG)
		if err != nil {
			t.Fatalf("%s: %s", login, err)
		}
		if gotAddress != address || worker != "rig.7" {
			t.Fatalf("%s: got %s and %q", login, gotAddress, worker)
		}
	}
	if _, worker, err := parseLogin(address, util.Bech32PrefixQuantumDAG); err != nil || worker != "" {
		t.Fatalf("a login without a worker name: %q, %v", worker, err)
	}
	if _, _, err := parseLogin("quantumdag:notanaddress", util.Bech32PrefixQuantumDAG); err == nil {
		t.Fatalf("expected an invalid address to be refused")
	}
}

func TestDifficultyConversions(t *testing.T) {
	if diffToTarget(1).Cmp(diff1Target) != 0 {
		t.Fatalf("difficulty 1 must be target 2^224-1")
	}
	if diffToTarget(1e-12).Cmp(maxTarget) != 0 || diffToTarget(0).Cmp(maxTarget) != 0 {
		t.Fatalf("a target above 2^256-1 must be clamped")
	}
	for _, diff := range []float64{1e-6, 0.25, 1, 4, 12345.678} {
		if got := targetToDiff(diffToTarget(diff)); got/diff < 0.999999 || got/diff > 1.000001 {
			t.Fatalf("difficulty %g round-trips to %g", diff, got)
		}
	}
}

func TestVardiff(t *testing.T) {
	start := time.Unix(1_700_000_000, 0)

	var v vardiffState
	v.reset(start)
	v.shares = 1
	if _, changed := v.next(1, 20, start.Add(5*time.Second)); changed {
		t.Fatalf("vardiff must not retarget within %s", vardiffMinElapsed)
	}

	// 30 shares in 30s at 20/min aimed for is a ratio of 3: retarget up at once.
	v.reset(start)
	v.shares = 30
	diff, changed := v.next(1, 20, start.Add(30*time.Second))
	if !changed || diff < 2.99 || diff > 3.01 {
		t.Fatalf("expected difficulty 3, got %g (changed %t)", diff, changed)
	}
	if v.shares != 0 || v.window != 0 {
		t.Fatalf("a retarget must restart the measurement")
	}

	// Too few shares only retarget down once the window has run out, and by at most vardiffMinRatio.
	v.reset(start)
	if _, changed := v.next(1, 20, start.Add(30*time.Second)); changed {
		t.Fatalf("a slow first window must not retarget early")
	}
	diff, changed = v.next(1, 20, start.Add(61*time.Second))
	if !changed || diff < 0.0999 || diff > 0.1001 {
		t.Fatalf("expected difficulty 0.1, got %g (changed %t)", diff, changed)
	}

	// A rate in its band moves on to the next, tighter window.
	v.reset(start)
	v.shares = 21
	if _, changed := v.next(1, 20, start.Add(61*time.Second)); changed || v.window != 1 {
		t.Fatalf("an in-band rate must advance the window, got window %d (changed %t)", v.window, changed)
	}
}
