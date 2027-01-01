package connmanager

import (
	"net"
	"slices"
	"strconv"
	"sync"
	"sync/atomic"
	"time"

	"github.com/QuantumDAG/QDAG/app/appmessage"
	"github.com/QuantumDAG/QDAG/infrastructure/network/dnsseed"
	"github.com/pkg/errors"

	"github.com/QuantumDAG/QDAG/infrastructure/network/addressmanager"

	"github.com/QuantumDAG/QDAG/infrastructure/network/netadapter"

	"github.com/QuantumDAG/QDAG/infrastructure/config"
)

// connectionRequest represents a user request (either through CLI or RPC) to connect to a certain node
type connectionRequest struct {
	address       string
	isPermanent   bool
	nextAttempt   time.Time
	retryDuration time.Duration
}

// ConnectionManager monitors that the current active connections satisfy the requirements of
// outgoing, requested and incoming connections
type ConnectionManager struct {
	cfg            *config.Config
	netAdapter     *netadapter.NetAdapter
	addressManager *addressmanager.AddressManager

	activeRequested  map[string]*connectionRequest
	pendingRequested map[string]*connectionRequest
	activeOutgoing   map[string]struct{}
	targetOutgoing   int
	activeIncoming   map[string]struct{}
	maxIncoming      int

	stop                   atomic.Uint32
	connectionRequestsLock sync.RWMutex

	resetLoopChan chan struct{}
	loopTicker    *time.Ticker

	// nextNoPeersWarning is when to warn that the node has no peers. Zero while it has some.
	nextNoPeersWarning time.Time
}

// New instantiates a new instance of a ConnectionManager
func New(cfg *config.Config, netAdapter *netadapter.NetAdapter, addressManager *addressmanager.AddressManager) (*ConnectionManager, error) {
	c := &ConnectionManager{
		cfg:              cfg,
		netAdapter:       netAdapter,
		addressManager:   addressManager,
		activeRequested:  map[string]*connectionRequest{},
		pendingRequested: map[string]*connectionRequest{},
		activeOutgoing:   map[string]struct{}{},
		activeIncoming:   map[string]struct{}{},
		resetLoopChan:    make(chan struct{}, 1),
		loopTicker:       time.NewTicker(connectionsLoopInterval),
	}

	connectPeers := cfg.AddPeers
	if len(cfg.ConnectPeers) > 0 {
		connectPeers = cfg.ConnectPeers
	}

	c.maxIncoming = cfg.MaxInboundPeers
	c.targetOutgoing = cfg.TargetOutboundPeers

	for _, connectPeer := range connectPeers {
		c.pendingRequested[connectPeer] = &connectionRequest{
			address:     connectPeer,
			isPermanent: true,
		}
	}

	return c, nil
}

// Start begins the operation of the ConnectionManager
func (c *ConnectionManager) Start() {
	spawn("ConnectionManager.connectionsLoop", c.connectionsLoop)
}

// Stop halts the operation of the ConnectionManager
func (c *ConnectionManager) Stop() {
	c.stop.Store(1)

	for _, connection := range c.netAdapter.P2PConnections() {
		connection.Disconnect()
	}

	c.loopTicker.Stop()
	// Force the next iteration so the connection loop will stop immediately and not after `connectionsLoopInterval`.
	c.run()
}

// run wakes the connection loop for an immediate iteration. It never blocks: the loop may be in the middle of an
// iteration or may have returned after Stop, and one pending wake-up is enough, since an iteration handles everything
// that is pending.
func (c *ConnectionManager) run() {
	select {
	case c.resetLoopChan <- struct{}{}:
	default:
	}
}

func (c *ConnectionManager) initiateConnection(address string) error {
	log.Debugf("Connecting to %s", address)
	return c.netAdapter.P2PConnect(address)
}

const (
	connectionsLoopInterval = 30 * time.Second

	// noPeersWarningDelay leaves time for the seed nodes, which are tried in the second iteration of the loop.
	noPeersWarningDelay    = time.Minute
	noPeersWarningInterval = 10 * time.Minute
)

func (c *ConnectionManager) connectionsLoop() {
	for c.stop.Load() == 0 {
		connections := c.netAdapter.P2PConnections()

		// We convert the connections list to a set, so that connections can be found quickly
		// Then we go over the set, classifying connection by category: requested, outgoing or incoming.
		// Every step removes all matching connections so that once we get to checkIncomingConnections -
		// the only connections left are the incoming ones
		connSet := convertToSet(connections)

		c.checkRequestedConnections(connSet)

		c.checkOutgoingConnections(connSet)

		c.checkIncomingConnections(connSet)

		if c.shouldWarnAboutNoPeers(time.Now(), c.ConnectionCount()) {
			log.Warnf("This node has no peers, so it does not follow the network. Check the internet connection, " +
				"or give it the address of another node with --addpeer")
		}

		c.waitTillNextIteration()
	}
}

// shouldWarnAboutNoPeers returns whether the node has been without peers for noPeersWarningDelay, and then once every
// noPeersWarningInterval until it has one.
func (c *ConnectionManager) shouldWarnAboutNoPeers(now time.Time, connectionCount int) bool {
	if connectionCount > 0 {
		c.nextNoPeersWarning = time.Time{}
		return false
	}
	if c.nextNoPeersWarning.IsZero() {
		c.nextNoPeersWarning = now.Add(noPeersWarningDelay)
		return false
	}
	if now.Before(c.nextNoPeersWarning) {
		return false
	}
	c.nextNoPeersWarning = now.Add(noPeersWarningInterval)
	return true
}

// ConnectionCount returns the count of the connected connections
func (c *ConnectionManager) ConnectionCount() int {
	return c.netAdapter.P2PConnectionCount()
}

// ErrCannotBanPermanent is the error returned when trying to ban a permanent peer.
var ErrCannotBanPermanent = errors.New("ErrCannotBanPermanent")

// Ban marks the given netConnection as banned
func (c *ConnectionManager) Ban(netConnection *netadapter.NetConnection) error {
	if c.isPermanent(netConnection.Address()) {
		return errors.Wrapf(ErrCannotBanPermanent, "Cannot ban %s because it's a permanent connection", netConnection.Address())
	}

	return c.addressManager.Ban(netConnection.NetAddress())
}

// BanByIP bans the given IP and disconnects from all the connection with that IP.
func (c *ConnectionManager) BanByIP(ip net.IP) error {
	ipHasPermanentConnection, err := c.ipHasPermanentConnection(ip)
	if err != nil {
		return err
	}

	if ipHasPermanentConnection {
		return errors.Wrapf(ErrCannotBanPermanent, "Cannot ban %s because it's a permanent connection", ip)
	}

	connections := c.netAdapter.P2PConnections()
	for _, conn := range connections {
		if conn.NetAddress().IP.Equal(ip) {
			conn.Disconnect()
		}
	}

	return c.addressManager.Ban(appmessage.NewNetAddressIPPort(ip, 0))
}

// IsBanned returns whether the given netConnection is banned
func (c *ConnectionManager) IsBanned(netConnection *netadapter.NetConnection) (bool, error) {
	// Hardcoded bans apply even to permanent (--connect / --addpeer) peers.
	// This saves us from downloading the UTXO set on IBD to find it's no good
	// When we _know_ these IPs are serving up an incompatible chain.
	// Foztor October 11 2027
	if ips, err := c.extractAddressIPs(netConnection.Address()); err == nil {
		for _, ip := range ips {
			if addressmanager.IsHardcodedBan(ip) {
				return true, nil
			}
		}
	}
	if c.isPermanent(netConnection.Address()) {
		return false, nil
	}

	return c.addressManager.IsBanned(netConnection.NetAddress())
}

func (c *ConnectionManager) waitTillNextIteration() {
	select {
	case <-c.resetLoopChan:
		c.loopTicker.Reset(connectionsLoopInterval)
	case <-c.loopTicker.C:
	}
}

func (c *ConnectionManager) isPermanent(addressString string) bool {
	c.connectionRequestsLock.RLock()
	defer c.connectionRequestsLock.RUnlock()

	connReq, _, err := c.findRequestedConnection(addressString)
	if err != nil {
		log.Warnf("Failed to determine whether %s is a permanent connection: %s", addressString, err)
		return false
	}

	return connReq != nil && connReq.isPermanent
}

func (c *ConnectionManager) ipHasPermanentConnection(ip net.IP) (bool, error) {
	c.connectionRequestsLock.RLock()
	defer c.connectionRequestsLock.RUnlock()

	for addr, conn := range c.activeRequested {
		if !conn.isPermanent {
			continue
		}

		ips, err := c.extractAddressIPs(addr)
		if err != nil {
			return false, err
		}

		for _, extractedIP := range ips {
			if extractedIP.Equal(ip) {
				return true, nil
			}
		}
	}

	for addr, conn := range c.pendingRequested {
		if !conn.isPermanent {
			continue
		}

		ips, err := c.extractAddressIPs(addr)
		if err != nil {
			return false, err
		}

		for _, extractedIP := range ips {
			if extractedIP.Equal(ip) {
				return true, nil
			}
		}
	}

	return false, nil
}

func (c *ConnectionManager) extractAddressIPs(address string) ([]net.IP, error) {
	host, _, err := net.SplitHostPort(address)
	if err != nil {
		return nil, err
	}

	ip := net.ParseIP(host)
	if ip == nil {
		return c.cfg.Lookup(host)
	}

	return []net.IP{ip}, nil
}

func (c *ConnectionManager) findRequestedConnection(address string) (*connectionRequest, string, error) {
	if connReq, ok := c.activeRequested[address]; ok {
		return connReq, address, nil
	}

	if connReq, ok := c.pendingRequested[address]; ok {
		return connReq, address, nil
	}

	matchingAddress, connReq, err := c.findMatchingRequestedConnectionByResolvedAddress(address, c.activeRequested)
	if err != nil {
		return nil, "", err
	}
	if connReq != nil {
		return connReq, matchingAddress, nil
	}

	matchingAddress, connReq, err = c.findMatchingRequestedConnectionByResolvedAddress(address, c.pendingRequested)
	if err != nil {
		return nil, "", err
	}
	if connReq != nil {
		return connReq, matchingAddress, nil
	}

	return nil, "", nil
}

func (c *ConnectionManager) findMatchingRequestedConnectionByResolvedAddress(address string,
	requested map[string]*connectionRequest,
) (string, *connectionRequest, error) {
	for requestedAddress, connReq := range requested {
		matches, err := c.addressesMatch(requestedAddress, address)
		if err != nil {
			return "", nil, err
		}
		if matches {
			return requestedAddress, connReq, nil
		}
	}

	return "", nil, nil
}

func (c *ConnectionManager) addressesMatch(firstAddress, secondAddress string) (bool, error) {
	firstHost, firstPort, err := net.SplitHostPort(firstAddress)
	if err != nil {
		return false, err
	}

	secondHost, secondPort, err := net.SplitHostPort(secondAddress)
	if err != nil {
		return false, err
	}

	if firstPort != secondPort {
		return false, nil
	}

	firstIPs, err := c.hostIPs(firstHost)
	if err != nil {
		return false, err
	}

	secondIPs, err := c.hostIPs(secondHost)
	if err != nil {
		return false, err
	}

	for _, firstIP := range firstIPs {
		if slices.ContainsFunc(secondIPs, firstIP.Equal) {
			return true, nil
		}
	}

	return false, nil
}

func (c *ConnectionManager) hostIPs(host string) ([]net.IP, error) {
	ip := net.ParseIP(host)
	if ip != nil {
		return []net.IP{ip}, nil
	}

	return c.cfg.Lookup(host)
}

func (c *ConnectionManager) seedFromDNS() {
	cfg := c.cfg
	if c.needsMoreOutboundPeers() && !cfg.DisableDNSSeed {
		if len(cfg.NetParams().SeedNodes) > 0 {
			spawn("ConnectionManager.addSeedNodes", c.addSeedNodes)
		}
		dnsseed.SeedFromDNS(cfg.NetParams(), cfg.DNSSeed, false, nil,
			cfg.Lookup, func(addresses []*appmessage.NetAddress) {
				// QDAG uses a lookup of the dns seeder here. Since seeder returns
				// IPs of nodes and not its own IP, we can not know real IP of
				// source. So we'll take first returned address as source.
				_ = c.addressManager.AddAddresses(addresses...)
			})

		dnsseed.SeedFromGRPC(cfg.NetParams(), cfg.GRPCSeed, false, nil,
			func(addresses []*appmessage.NetAddress) {
				_ = c.addressManager.AddAddresses(addresses...)
			})
	}
}

// addSeedNodes adds the network's seed nodes to the addresses to connect to.
func (c *ConnectionManager) addSeedNodes() {
	for _, seedNode := range c.cfg.NetParams().SeedNodes {
		host, portString, err := net.SplitHostPort(seedNode)
		if err != nil {
			log.Errorf("Invalid seed node %s: %s", seedNode, err)
			continue
		}
		port, err := strconv.ParseUint(portString, 10, 16)
		if err != nil {
			log.Errorf("Invalid seed node %s: %s", seedNode, err)
			continue
		}
		ips, err := c.hostIPs(host)
		if err != nil {
			log.Infof("Could not look up seed node %s: %s", seedNode, err)
			continue
		}
		for _, ip := range ips {
			_ = c.addressManager.AddAddresses(appmessage.NewNetAddressIPPort(ip, uint16(port)))
		}
	}
}

func (c *ConnectionManager) needsMoreOutboundPeers() bool {
	return len(c.activeOutgoing) < c.targetOutgoing
}
