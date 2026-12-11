package handshake

import (
	"net"
	"testing"

	"github.com/HoosatNetwork/HTND/v2/domain"
	"github.com/HoosatNetwork/HTND/v2/infrastructure/config"
	"github.com/HoosatNetwork/HTND/v2/infrastructure/network/addressmanager"
	"github.com/HoosatNetwork/HTND/v2/infrastructure/network/netadapter"
	"github.com/HoosatNetwork/HTND/v2/infrastructure/network/netadapter/router"
)

type handshakeContext struct {
	HandleHandshakeContext
	cfg            *config.Config
	netAdapter     *netadapter.NetAdapter
	addressManager *addressmanager.AddressManager
	domain         domain.Domain
}

func (c handshakeContext) Config() *config.Config                         { return c.cfg }
func (c handshakeContext) NetAdapter() *netadapter.NetAdapter             { return c.netAdapter }
func (c handshakeContext) AddressManager() *addressmanager.AddressManager { return c.addressManager }
func (c handshakeContext) Domain() domain.Domain                          { return c.domain }

// loopbackNetConnection returns a NetConnection of a real loopback connection between two net adapters, which
// nothing reads from or writes to.
func loopbackNetConnection(t *testing.T) (*netadapter.NetConnection, *netadapter.NetAdapter) {
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	address := listener.Addr().String()
	_ = listener.Close()

	listeningCfg := config.DefaultConfig()
	listeningCfg.Listeners = []string{address}
	listening, err := netadapter.NewNetAdapter(listeningCfg)
	if err != nil {
		t.Fatal(err)
	}
	listening.SetP2PRouterInitializer(func(*router.Router, *netadapter.NetConnection) {})
	listening.SetRPCRouterInitializer(func(*router.Router, *netadapter.NetConnection) {})
	if err := listening.Start(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = listening.Stop() })

	dialingCfg := config.DefaultConfig()
	dialingCfg.Listeners = nil
	dialing, err := netadapter.NewNetAdapter(dialingCfg)
	if err != nil {
		t.Fatal(err)
	}
	connections := make(chan *netadapter.NetConnection, 1)
	dialing.SetP2PRouterInitializer(func(_ *router.Router, netConnection *netadapter.NetConnection) {
		connections <- netConnection
	})
	dialing.SetRPCRouterInitializer(func(*router.Router, *netadapter.NetConnection) {})
	if err := dialing.Start(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = dialing.Stop() })
	if err := dialing.P2PConnect(address); err != nil {
		t.Fatal(err)
	}
	return <-connections, dialing
}
