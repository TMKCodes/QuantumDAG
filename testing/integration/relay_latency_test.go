package integration

import (
	"io"
	"net"
	"sort"
	"sync"
	"testing"
	"time"

	"github.com/QuantumDAG/QDAG/v2/app/appmessage"
	"github.com/QuantumDAG/QDAG/v2/domain/consensus/utils/consensushashing"
)

// startLatencyProxy listens on a loopback address and forwards every connection to target, delivering each
// chunk of bytes oneWayDelay after it was read. Chunks do not wait for each other, so the proxy adds latency
// without limiting bandwidth. It returns the address to dial.
func startLatencyProxy(t *testing.T, target string, oneWayDelay time.Duration) string {
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("Listen: %+v", err)
	}
	var lock sync.Mutex
	var connections []net.Conn
	t.Cleanup(func() {
		listener.Close()
		lock.Lock()
		defer lock.Unlock()
		for _, connection := range connections {
			connection.Close()
		}
	})

	type chunk struct {
		data      []byte
		deliverAt time.Time
	}
	forward := func(destination, source net.Conn) {
		chunks := make(chan chunk, 1<<14)
		go func() {
			defer close(chunks)
			for {
				buffer := make([]byte, 64*1024)
				n, err := source.Read(buffer)
				if n > 0 {
					chunks <- chunk{data: buffer[:n], deliverAt: time.Now().Add(oneWayDelay)}
				}
				if err != nil {
					return
				}
			}
		}()
		go func() {
			defer destination.Close()
			for chunk := range chunks {
				time.Sleep(time.Until(chunk.deliverAt))
				if _, err := destination.Write(chunk.data); err != nil {
					_, _ = io.Copy(io.Discard, source)
					return
				}
			}
		}()
	}
	go func() {
		for {
			client, err := listener.Accept()
			if err != nil {
				return
			}
			server, err := net.Dial("tcp", target)
			if err != nil {
				client.Close()
				continue
			}
			lock.Lock()
			connections = append(connections, client, server)
			lock.Unlock()
			forward(server, client)
			forward(client, server)
		}
	}()
	return listener.Addr().String()
}

// TestRelayKeepsUpOverLatency mines faster than one block per round trip on one node and checks that a peer
// 50 ms of round trip away keeps up. The relay flow used to request a block only once it had received and
// processed the previous one, so it could not take more than one block per round trip: at 50 ms and 50 blocks
// per second it fell further behind with every block.
func TestRelayKeepsUpOverLatency(t *testing.T) {
	const (
		roundTrip     = 50 * time.Millisecond
		blockInterval = 20 * time.Millisecond
		blockCount    = 150
		maxLag        = time.Second
	)
	harnesses, teardown := setupHarnesses(t, []*harnessParams{
		{p2pAddress: p2pAddress1, rpcAddress: rpcAddress1, miningAddress: miningAddress1, miningAddressPrivateKey: miningAddress1PrivateKey},
		{p2pAddress: p2pAddress2, rpcAddress: rpcAddress2, miningAddress: miningAddress2, miningAddressPrivateKey: miningAddress2PrivateKey},
	})
	defer teardown()
	miner, receiver := harnesses[0], harnesses[1]

	throughProxy := *miner
	throughProxy.p2pAddress = startLatencyProxy(t, miner.p2pAddress, roundTrip/2)
	connect(t, &throughProxy, receiver)

	type arrival struct {
		hash string
		at   time.Time
	}
	arrivals := make(chan arrival, blockCount)
	setOnBlockAddedHandler(t, receiver, func(notification *appmessage.BlockAddedNotificationMessage) {
		at := time.Now()
		block, err := appmessage.RPCBlockToDomainBlock(notification.Block, "")
		if err != nil {
			t.Errorf("RPCBlockToDomainBlock: %+v", err)
			return
		}
		arrivals <- arrival{hash: consensushashing.BlockHash(block).String(), at: at}
	})

	minedAt := make(map[string]time.Time, blockCount)
	start := time.Now()
	for i := range blockCount {
		time.Sleep(time.Until(start.Add(time.Duration(i) * blockInterval)))
		block := mineNextBlock(t, miner)
		minedAt[consensushashing.BlockHash(block).String()] = time.Now()
	}
	minedIn := time.Since(start)

	lags := make([]time.Duration, 0, blockCount)
	var lastLag time.Duration
	timeout := time.After(defaultTimeout)
	for len(lags) < blockCount {
		select {
		case arrival := <-arrivals:
			lastLag = arrival.at.Sub(minedAt[arrival.hash])
			lags = append(lags, lastLag)
		case <-timeout:
			t.Fatalf("only %d of %d blocks arrived", len(lags), blockCount)
		}
	}
	sort.Slice(lags, func(i, j int) bool { return lags[i] < lags[j] })
	t.Logf("mined %d blocks in %s; lag: median %s, max %s, last block %s",
		blockCount, minedIn, lags[blockCount/2], lags[blockCount-1], lastLag)
	if lastLag > maxLag {
		t.Fatalf("the last block arrived %s after it was mined, want at most %s: relay does not keep up", lastLag, maxLag)
	}
}
