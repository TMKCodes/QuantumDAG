package seeder

import (
	"context"
	"net"
	"net/netip"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/QuantumDAG/QDAG/v2/app"
	"github.com/QuantumDAG/QDAG/v2/app/appmessage"
	"github.com/QuantumDAG/QDAG/v2/domain/dagconfig"
	"github.com/QuantumDAG/QDAG/v2/infrastructure/config"
	"github.com/QuantumDAG/QDAG/v2/infrastructure/db/database/pebble"
	"github.com/QuantumDAG/QDAG/v2/infrastructure/network/dnsseed"
)

func freePort(t *testing.T) string {
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("Listen: %+v", err)
	}
	defer listener.Close()
	_, port, _ := net.SplitHostPort(listener.Addr().String())
	return port
}

// startNode runs a real node that tells its peers it is reachable at externalIPs.
func startNode(t *testing.T, externalIPs ...string) (*dagconfig.Params, *app.ComponentManager, address) {
	params := dagconfig.SimnetParams
	params.DefaultPort = freePort(t)
	params.AcceptUnroutable = true
	cfg := config.DefaultConfig()
	cfg.ActiveNetParams = &params
	cfg.Simnet = true
	cfg.AppDir = t.TempDir()
	cfg.Listeners = []string{net.JoinHostPort("127.0.0.1", params.DefaultPort)}
	cfg.RPCListeners = []string{"127.0.0.1:0"}
	cfg.ExternalIPs = externalIPs
	cfg.TargetOutboundPeers = 0
	cfg.DisableDNSSeed = true
	cfg.EnableBanning = true
	cfg.AutoUpdateEnabled = config.Bool(false)

	db, err := pebble.NewPebbleDB(filepath.Join(cfg.AppDir, "db"), 8)
	if err != nil {
		t.Fatalf("NewPebbleDB: %+v", err)
	}
	node, err := app.NewComponentManager(cfg, db, make(chan struct{}))
	if err != nil {
		t.Fatalf("NewComponentManager: %+v", err)
	}
	node.Start()
	t.Cleanup(func() {
		if !node.Stop() {
			t.Errorf("the node did not stop cleanly")
			return
		}
		if err := db.Close(); err != nil {
			t.Errorf("closing the database: %+v", err)
		}
	})
	return &params, node, netip.MustParseAddrPort(cfg.Listeners[0])
}

func newTestSeeder(t *testing.T, params *dagconfig.Params, peer string) *Seeder {
	s, err := New(&Config{
		Params: params, Peers: []string{peer}, AddressFile: filepath.Join(t.TempDir(), "peers.json"),
		Zone: "seed.example.com", Nameserver: "ns.example.com",
		DNSListen: "127.0.0.1:0", GRPCListen: "127.0.0.1:0",
		Workers: 4, RecheckPeriod: testRecheckPeriod, Log: testLog, serveLoopback: true,
	})
	if err != nil {
		t.Fatalf("New: %+v", err)
	}
	t.Cleanup(s.Stop)
	return s
}

// TestSeedRealNode crawls a real node and finds it again the way a new node looks for peers.
func TestSeedRealNode(t *testing.T) {
	params, _, nodeAddress := startNode(t)
	s := newTestSeeder(t, params, "127.0.0.1") // on the default port
	if err := s.Start(); err != nil {
		t.Fatalf("Start: %+v", err)
	}
	for deadline := time.Now().Add(20 * time.Second); ; time.Sleep(50 * time.Millisecond) {
		if _, ipv4, _ := s.book.counts(time.Now()); ipv4 == 1 {
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("the node was not found")
		}
	}

	check := func(protocol string, addresses []*appmessage.NetAddress) {
		if len(addresses) != 1 || addresses[0].TCPAddress().AddrPort().Port() != nodeAddress.Port() ||
			!addresses[0].IP.IsLoopback() {
			t.Errorf("%s seeding returned %v, want %s", protocol, addresses, nodeAddress)
		}
	}
	for _, network := range []string{"udp", "tcp"} {
		resolver := &net.Resolver{PreferGo: true, Dial: func(ctx context.Context, _, _ string) (net.Conn, error) {
			return (&net.Dialer{}).DialContext(ctx, network, s.dns.addr().String())
		}}
		found := make(chan []*appmessage.NetAddress, 1)
		dnsseed.SeedFromDNS(params, "seed.example.com", false, nil, func(host string) ([]net.IP, error) {
			return resolver.LookupIP(context.Background(), "ip", host)
		}, func(addresses []*appmessage.NetAddress) { found <- addresses })
		select {
		case addresses := <-found:
			check("DNS over "+network, addresses)
		case <-time.After(10 * time.Second):
			t.Errorf("DNS seeding over %s found nothing", network)
		}
	}
	found := make(chan []*appmessage.NetAddress, 1)
	dnsseed.SeedFromGRPC(params, s.grpcAddr.String(), false, nil, func(addresses []*appmessage.NetAddress) { found <- addresses })
	select {
	case addresses := <-found:
		check("gRPC", addresses)
	case <-time.After(10 * time.Second):
		t.Errorf("gRPC seeding found nothing")
	}

	s.Stop()
	restarted := newAddressBook(nodeAddress.Port(), testRecheckPeriod, true, true)
	if err := restarted.load(s.cfg.AddressFile); err != nil {
		t.Fatalf("load: %+v", err)
	}
	if _, ipv4, _ := restarted.counts(time.Now()); ipv4 != 1 {
		t.Errorf("the node was not saved")
	}
}

// TestProbe pins what a probe learns from a node: its user agent, and the addresses it knows.
func TestProbe(t *testing.T) {
	params, node, nodeAddress := startNode(t, "10.255.255.1")
	external := netip.AddrPortFrom(netip.MustParseAddr("10.255.255.1"), nodeAddress.Port())
	gossiped := netip.MustParseAddrPort("10.255.255.2:1234")
	err := node.AddressManager().AddAddress(appmessage.NewNetAddressIPPort(gossiped.Addr().AsSlice(), gossiped.Port()))
	if err != nil {
		t.Fatalf("AddAddress: %+v", err)
	}
	s := newTestSeeder(t, params, nodeAddress.String())

	result, err := s.prober.probe(s.ctx, nodeAddress)
	if err != nil {
		t.Fatalf("probe: %+v", err)
	}
	if !strings.HasPrefix(result.userAgent, "/qdag:") || !slices.Equal(result.addresses, []address{external, gossiped}) {
		t.Errorf("got %+v, want the addresses %s and %s", result, external, gossiped)
	}

	// Again, because the network adapter allows one connection to an address: the first must be gone.
	s.book.addConfigured(nodeAddress, time.Now())
	s.probe(nodeAddress)
	if known, ipv4, _ := s.book.counts(time.Now()); known != 3 || ipv4 != 1 {
		t.Errorf("%d nodes known and %d served after the probe", known, ipv4)
	}

	otherNetwork := *params
	otherNetwork.Name = "some-other-network"
	other := newTestSeeder(t, &otherNetwork, nodeAddress.String())
	if _, err := other.prober.probe(other.ctx, nodeAddress); err == nil {
		t.Errorf("a node of another network was accepted")
	}
	// Every node starts with some bans of its own, so look for this one.
	if slices.ContainsFunc(node.AddressManager().BannedAddresses(), func(banned *appmessage.NetAddress) bool {
		return banned.IP.IsLoopback()
	}) {
		t.Errorf("the seeder got itself banned by a node of another network")
	}

	if _, err := s.prober.probe(s.ctx, netip.AddrPortFrom(nodeAddress.Addr(), mustPort(t, freePort(t)))); err == nil {
		t.Errorf("a closed port was accepted")
	}
}

func mustPort(t *testing.T, port string) uint16 {
	number, err := strconv.ParseUint(port, 10, 16)
	if err != nil {
		t.Fatalf("ParseUint: %+v", err)
	}
	return uint16(number)
}

func TestNewRejects(t *testing.T) {
	for name, change := range map[string]func(*Config){
		"no peers":            func(cfg *Config) { cfg.Peers = nil },
		"no workers":          func(cfg *Config) { cfg.Workers = 0 },
		"slow recheck":        func(cfg *Config) { cfg.RecheckPeriod = 2 * goodPeriod },
		"name server in zone": func(cfg *Config) { cfg.Nameserver = "ns.seed.example.com" },
	} {
		cfg := &Config{
			Params: &dagconfig.SimnetParams, Peers: []string{"127.0.0.1"}, Workers: 1, RecheckPeriod: testRecheckPeriod,
			Zone: "seed.example.com", Nameserver: "ns.example.com", Log: testLog,
		}
		change(cfg)
		if _, err := New(cfg); err == nil {
			t.Errorf("%s was accepted", name)
		}
	}
}
