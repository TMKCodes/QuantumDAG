package main

import (
	"context"
	"fmt"

	"github.com/QuantumDAG/QDAG/v2/cmd/qdagwallet/daemon/client"
	"github.com/QuantumDAG/QDAG/v2/cmd/qdagwallet/daemon/pb"
)

func showAddresses(conf *showAddressesConfig) error {
	daemonClient, tearDown, err := client.Connect(conf.DaemonAddress)
	if err != nil {
		return err
	}
	defer tearDown()

	ctx, cancel := context.WithTimeout(context.Background(), daemonTimeout)
	defer cancel()

	addressType, err := requestedAddressType(conf.AddressType, conf.IncludaAll)
	if err != nil {
		return err
	}

	request := &pb.ShowAddressesRequest{AddressType: addressType}
	if conf.IncludaAll {
		request.IncludeAll = true
	}

	response, err := daemonClient.ShowAddresses(ctx, request)
	if err != nil {
		return err
	}

	header := "Addresses"
	if conf.IncludaAll {
		header = "Addresses (P2PK, P2PKH, P2SH)"
	}
	fmt.Printf("%s (%d):\n", header, len(response.Address))
	for _, address := range response.Address {
		fmt.Println(address)
	}

	if conf.AddressType == "" && !conf.IncludaAll {
		fmt.Printf("\nThese are the wallet's ML-DSA-87 addresses, the default type. For others pass --address-type, " +
			"or --include-all for every Schnorr or ECDSA form. An imported wallet has only Schnorr addresses, shown above.\n")
	}
	fmt.Printf("\nNote: the above are only addresses that were manually created by the 'new-address' command. If you want to see a list of all addresses, including change addresses, " +
		"that have a positive balance, use the command 'balance -v'\n")
	return nil
}
