package server

import (
	"encoding/hex"
	"fmt"
	"net"
	"slices"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/HoosatNetwork/HTND/v2/app/appmessage"
	"github.com/HoosatNetwork/HTND/v2/cmd/htnwallet/libhtnwallet"
	"github.com/HoosatNetwork/HTND/v2/cmd/htnwallet/libhtnwallet/serialization"
	"github.com/HoosatNetwork/HTND/v2/domain/consensus/utils/txscript"
	"github.com/HoosatNetwork/HTND/v2/infrastructure/network/netadapter/server/grpcserver/protowire"
	"github.com/HoosatNetwork/HTND/v2/infrastructure/network/rpcclient"
	"github.com/HoosatNetwork/HTND/v2/util"
	"github.com/HoosatNetwork/HTND/v2/version"
	"google.golang.org/grpc"
)

// sentTransactionInputs counts a built transaction's inputs by kind.
type sentTransactionInputs struct{ mldsa44, other int }

func countInputs(t *testing.T, transactions [][]byte) sentTransactionInputs {
	t.Helper()
	if len(transactions) != 1 {
		t.Fatalf("got %d transactions, want 1", len(transactions))
	}
	partiallySigned, err := serialization.DeserializePartiallySignedTransaction(transactions[0])
	if err != nil {
		t.Fatalf("DeserializePartiallySignedTransaction: %+v", err)
	}
	var inputs sentTransactionInputs
	for _, input := range partiallySigned.PartiallySignedInputs {
		if libhtnwallet.IsMLDSA44Input(input) {
			inputs.mldsa44++
		} else {
			inputs.other++
		}
	}
	return inputs
}

// coinNode is a node RPC server that holds the coins in coins, by address, and reports virtualDAAScore.
type coinNode struct {
	protowire.UnimplementedRPCServer
	coins           []*appmessage.UTXOsByAddressesEntry
	balances        []*appmessage.BalancesByAddressesEntry
	virtualDAAScore atomic.Uint64
}

func (n *coinNode) MessageStream(stream protowire.RPC_MessageStreamServer) error {
	for {
		request, err := stream.Recv()
		if err != nil {
			return nil
		}
		appMessage, err := request.ToAppMessage()
		if err != nil {
			return err
		}
		var response appmessage.Message
		switch message := appMessage.(type) {
		case *appmessage.GetInfoRequestMessage:
			response = appmessage.NewGetInfoResponseMessage("", 0, version.Version(), false, true, true, 0, 0, "")
		case *appmessage.GetBlockDAGInfoRequestMessage:
			response = &appmessage.GetBlockDAGInfoResponseMessage{VirtualDAAScore: n.virtualDAAScore.Load()}
		case *appmessage.GetMempoolEntriesByAddressesRequestMessage:
			response = appmessage.NewGetMempoolEntriesByAddressesResponseMessage(nil)
		case *appmessage.GetBalancesByAddressesRequestMessage:
			var entries []*appmessage.BalancesByAddressesEntry
			for _, balance := range n.balances {
				if slices.Contains(message.Addresses, balance.Address) {
					entries = append(entries, balance)
				}
			}
			response = appmessage.NewGetBalancesByAddressesResponse(entries)
		case *appmessage.GetUTXOsByAddressesRequestMessage:
			var entries []*appmessage.UTXOsByAddressesEntry
			for _, coin := range n.coins {
				if slices.Contains(message.Addresses, coin.Address) {
					entries = append(entries, coin)
				}
			}
			response = appmessage.NewGetUTXOsByAddressesResponseMessage(entries)
		default:
			continue
		}
		protoResponse, err := protowire.FromAppMessage(response)
		if err != nil {
			return err
		}
		if err := stream.Send(protoResponse); err != nil {
			return nil
		}
	}
}

func connectCoinNode(t *testing.T, s *server, node *coinNode) {
	t.Helper()
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("Listen: %+v", err)
	}
	grpcServer := grpc.NewServer()
	protowire.RegisterRPCServer(grpcServer, node)
	go func() { _ = grpcServer.Serve(listener) }()
	t.Cleanup(grpcServer.Stop)
	rpc, err := rpcclient.NewRPCClient(listener.Addr().String())
	if err != nil {
		t.Fatalf("NewRPCClient: %+v", err)
	}
	t.Cleanup(func() { _ = rpc.Close() })
	rpc.SetTimeout(5 * time.Second)
	s.rpcClient = rpc
	s.backgroundRPCClient = rpc
}

func testNodeCoin(t *testing.T, address util.Address, id byte, amount, score uint64) *appmessage.UTXOsByAddressesEntry {
	t.Helper()
	script, err := txscript.PayToAddrScript(address)
	if err != nil {
		t.Fatalf("PayToAddrScript: %v", err)
	}
	return &appmessage.UTXOsByAddressesEntry{
		Address:  address.String(),
		Outpoint: &appmessage.RPCOutpoint{TransactionID: strings.Repeat(fmt.Sprintf("%02x", id), 32)},
		UTXOEntry: &appmessage.RPCUTXOEntry{
			Amount: amount, BlockDAAScore: score,
			ScriptPublicKey: &appmessage.RPCScriptPublicKey{Version: script.Version, Script: hex.EncodeToString(script.Script)},
		},
	}
}
