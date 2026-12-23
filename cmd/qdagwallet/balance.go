package main

import (
	"context"
	"fmt"

	"github.com/QuantumDAG/QDAG/v2/cmd/qdagwallet/daemon/client"
	"github.com/QuantumDAG/QDAG/v2/cmd/qdagwallet/daemon/pb"
	"github.com/QuantumDAG/QDAG/v2/cmd/qdagwallet/utils"
)

func balance(conf *balanceConfig) error {
	daemonClient, tearDown, err := client.Connect(conf.DaemonAddress)
	if err != nil {
		return err
	}
	defer tearDown()

	ctx, cancel := context.WithTimeout(context.Background(), daemonTimeout)
	defer cancel()
	response, err := daemonClient.GetBalance(ctx, &pb.GetBalanceRequest{})
	if err != nil {
		return err
	}

	pendingSuffix := ""
	if response.Pending > 0 {
		pendingSuffix = " (pending)"
	}
	if conf.Verbose {
		pendingSuffix = ""
		println("Address                                                                       Available              Pending")
		println("------------------------------------------------------------------------------------------------------------")
		for _, addressBalance := range response.AddressBalances {
			fmt.Printf("%s %s %s\n", addressBalance.Address, utils.FomatHSAT(addressBalance.Available), utils.FomatHSAT(addressBalance.Pending))
		}
		println("------------------------------------------------------------------------------------------------------------")
		print("                                                 ")
	}
	fmt.Printf("Total balance, %s %s  %s%s\n", conf.NetParams().Ticker(), utils.FomatHSAT(response.Available), utils.FomatHSAT(response.Pending), pendingSuffix)

	return nil
}
