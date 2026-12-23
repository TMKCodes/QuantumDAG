package seeder

import (
	"context"
	"net/netip"
	"sync"
	"time"

	"github.com/QuantumDAG/QDAG/v2/app/appmessage"
	"github.com/QuantumDAG/QDAG/v2/domain/dagconfig"
	"github.com/QuantumDAG/QDAG/v2/infrastructure/config"
	"github.com/QuantumDAG/QDAG/v2/infrastructure/network/netadapter"
	"github.com/QuantumDAG/QDAG/v2/infrastructure/network/netadapter/router"
	"github.com/QuantumDAG/QDAG/v2/util/mstime"
	"github.com/QuantumDAG/QDAG/v2/version"
	"github.com/pkg/errors"
)

const (
	// probeTimeout bounds the conversation with a node once it is connected.
	probeTimeout = 15 * time.Second
	// maxMessageSize bounds what a node can make the seeder buffer. The largest message a probe expects
	// is a list of 1,000 addresses, but a node also announces and requests other things meanwhile.
	maxMessageSize = 4 * 1024 * 1024
	// maxUserAgentLength is how much of a node's user agent is kept.
	maxUserAgentLength = 256
)

var errProbeTimeout = errors.New("the node took too long")

type probeResult struct {
	userAgent string
	addresses []address
}

func (r *probeResult) addAddress(netAddress *appmessage.NetAddress) {
	if netAddress == nil {
		return
	}
	if ip, ok := netip.AddrFromSlice(netAddress.IP); ok {
		r.addresses = append(r.addresses, newAddress(ip, netAddress.Port))
	}
}

// probeConnection is a connection made by a probe. Every message the node sends goes to one route, so
// that the probe sees them in order.
type probeConnection struct {
	netConnection *netadapter.NetConnection
	incoming      *router.Route
	outgoing      *router.Route
}

// prober connects to nodes, does the P2P handshake as a node would, and asks for their addresses.
type prober struct {
	params     *dagconfig.Params
	netAdapter *netadapter.NetAdapter

	mu          sync.Mutex
	connections map[string]*probeConnection
}

func newProber(params *dagconfig.Params) (*prober, error) {
	cfg := config.DefaultConfig()
	cfg.ActiveNetParams = params
	// The seeder only dials out.
	cfg.Listeners = nil
	cfg.RPCListeners = nil
	cfg.MaxInboundPeers = 0
	cfg.P2PMaxMessageSize = maxMessageSize

	netAdapter, err := netadapter.NewNetAdapter(cfg)
	if err != nil {
		return nil, err
	}
	p := &prober{params: params, netAdapter: netAdapter, connections: make(map[string]*probeConnection)}
	netAdapter.SetP2PRouterInitializer(p.initializeRouter)
	netAdapter.SetRPCRouterInitializer(func(*router.Router, *netadapter.NetConnection) {})
	if err := netAdapter.Start(); err != nil {
		return nil, err
	}
	return p, nil
}

func (p *prober) stop() {
	_ = p.netAdapter.Stop()
}

// initializeRouter runs inside P2PConnect, and leaves the connection for the probe that made it.
func (p *prober) initializeRouter(r *router.Router, netConnection *netadapter.NetConnection) {
	commands := make([]appmessage.MessageCommand, 0, len(appmessage.ProtocolMessageCommandToString))
	for command := range appmessage.ProtocolMessageCommandToString {
		commands = append(commands, command)
	}
	incoming, err := r.AddIncomingRoute("probe", commands)
	if err != nil {
		// Only a programming error gets here: the router is new and has no other routes.
		panic(err)
	}
	p.mu.Lock()
	defer p.mu.Unlock()
	p.connections[netConnection.Address()] = &probeConnection{
		netConnection: netConnection, incoming: incoming, outgoing: r.OutgoingRoute(),
	}
}

func (p *prober) takeConnection(addr string) *probeConnection {
	p.mu.Lock()
	defer p.mu.Unlock()
	connection := p.connections[addr]
	delete(p.connections, addr)
	return connection
}

// probe returns an error unless addr is a node of this network that speaks the current protocol version.
// It must not run twice at the same time for one address.
func (p *prober) probe(ctx context.Context, addr address) (*probeResult, error) {
	err := p.netAdapter.P2PConnect(addr.String())
	connection := p.takeConnection(addr.String())
	if connection != nil {
		defer connection.netConnection.Disconnect()
	}
	if err != nil {
		return nil, err
	}
	if connection == nil {
		return nil, errors.Errorf("no connection to %s", addr)
	}
	stopWatching := context.AfterFunc(ctx, connection.netConnection.Disconnect)
	defer stopWatching()
	return p.converse(connection)
}

// converse mirrors what a node does on a new connection: both sides send a version and acknowledge the
// other's, then both say they are ready, and only then does the node listen for an address request. Unlike a
// node, the seeder waits for the other's version before it sends its own: a node bans whoever tells it the
// name of another network, and an address may have moved to one.
func (p *prober) converse(connection *probeConnection) (*probeResult, error) {
	result := &probeResult{}
	gotVersion, gotVerAck, gotReady := false, false, false
	deadline := time.Now().Add(probeTimeout)
	for {
		remaining := time.Until(deadline)
		if remaining <= 0 {
			return p.finish(result, gotReady, errProbeTimeout)
		}
		message, err := connection.incoming.DequeueWithTimeout(remaining)
		if err != nil {
			return p.finish(result, gotReady, err)
		}

		var reply appmessage.Message
		switch message := message.(type) {
		case *appmessage.MsgVersion:
			if message.Network != p.params.Name {
				return nil, errors.Errorf("the node is on network %q", message.Network)
			}
			if message.ProtocolVersion < config.MinProtocolVersion {
				return nil, errors.Errorf("the node speaks protocol version %d", message.ProtocolVersion)
			}
			result.userAgent = message.UserAgent[:min(len(message.UserAgent), maxUserAgentLength)]
			// A node does not list itself among the addresses it knows.
			result.addAddress(message.Address)
			gotVersion = true
			if err := connection.outgoing.Enqueue(p.version()); err != nil {
				return nil, err
			}
			reply = appmessage.NewMsgVerAck()
		case *appmessage.MsgVerAck:
			gotVerAck = true
		case *appmessage.MsgReady:
			if !gotVersion || !gotVerAck {
				return nil, errors.New("the node was ready before the handshake was done")
			}
			gotReady = true
			if err := connection.outgoing.Enqueue(appmessage.NewMsgReady()); err != nil {
				return nil, err
			}
			reply = appmessage.NewMsgRequestAddresses(true, nil)
		case *appmessage.MsgRequestAddresses:
			reply = appmessage.NewMsgAddresses(nil)
		case *appmessage.MsgPing:
			reply = appmessage.NewMsgPong(message.Nonce)
		case *appmessage.MsgAddresses:
			if !gotReady {
				return nil, errors.New("the node sent addresses before the handshake was done")
			}
			if len(message.AddressList) > appmessage.MaxAddressesPerMsg {
				return nil, errors.Errorf("the node sent %d addresses", len(message.AddressList))
			}
			for _, netAddress := range message.AddressList {
				result.addAddress(netAddress)
			}
			return result, nil
		case *appmessage.MsgReject:
			return nil, errors.Errorf("the node rejected the connection: %s", message.Reason)
		}
		if reply != nil {
			if err := connection.outgoing.Enqueue(reply); err != nil {
				return p.finish(result, gotReady, err)
			}
		}
	}
}

func (p *prober) version() *appmessage.MsgVersion {
	return &appmessage.MsgVersion{
		ProtocolVersion: config.MaxProtocolVersion,
		Network:         p.params.Name,
		Services:        appmessage.DefaultServices,
		Timestamp:       mstime.Now(),
		ID:              p.netAdapter.ID(),
		UserAgent:       "/qdagseeder:" + version.Version() + "/",
		DisableRelayTx:  true,
	}
}

// finish ends a conversation that did not reach the node's addresses. A node that finished the handshake is
// a working peer even so.
func (p *prober) finish(result *probeResult, gotReady bool, err error) (*probeResult, error) {
	if gotReady {
		return result, nil
	}
	return nil, err
}
