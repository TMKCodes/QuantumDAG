package integration

import (
	"testing"

	"github.com/QuantumDAG/QDAG/v2/app/appmessage"
)

func TestVirtualSelectedParentBlueScoreAndVirtualDAAScore(t *testing.T) {
	// Setup a single qdag instance
	harnessParams := &harnessParams{
		p2pAddress:              p2pAddress1,
		rpcAddress:              rpcAddress1,
		miningAddress:           miningAddress1,
		miningAddressPrivateKey: miningAddress1PrivateKey,
		utxoIndex:               true,
	}
	qdag, teardown := setupHarness(t, harnessParams)
	defer teardown()

	// Make sure that the initial selected parent blue score is 0
	response, err := qdag.rpcClient.GetVirtualSelectedParentBlueScore()
	if err != nil {
		t.Fatalf("Error getting virtual selected parent blue score: %s", err)
	}
	if response.BlueScore != 0 {
		t.Fatalf("Unexpected virtual selected parent blue score. Want: %d, got: %d",
			0, response.BlueScore)
	}

	// Register to virtual selected parent blue score changes
	onVirtualSelectedParentBlueScoreChangedChan := make(chan *appmessage.VirtualSelectedParentBlueScoreChangedNotificationMessage)
	err = qdag.rpcClient.RegisterForVirtualSelectedParentBlueScoreChangedNotifications(
		func(notification *appmessage.VirtualSelectedParentBlueScoreChangedNotificationMessage) {
			onVirtualSelectedParentBlueScoreChangedChan <- notification
		})
	if err != nil {
		t.Fatalf("Failed to register for virtual selected parent "+
			"blue score change notifications: %s", err)
	}

	// Register to virtual DAA score changes
	onVirtualDaaScoreChangedChan := make(chan *appmessage.VirtualDaaScoreChangedNotificationMessage)
	err = qdag.rpcClient.RegisterForVirtualDaaScoreChangedNotifications(
		func(notification *appmessage.VirtualDaaScoreChangedNotificationMessage) {
			onVirtualDaaScoreChangedChan <- notification
		})
	if err != nil {
		t.Fatalf("Failed to register for virtual DAA score change notifications: %s", err)
	}

	// Mine some blocks and make sure that the notifications
	// report correct values
	const blockAmountToMine = 100
	for i := range uint64(blockAmountToMine) {
		mineNextBlock(t, qdag)
		blueScoreChangedNotification := <-onVirtualSelectedParentBlueScoreChangedChan
		expectedBlueScore := 1 + i
		if blueScoreChangedNotification.VirtualSelectedParentBlueScore != expectedBlueScore {
			t.Fatalf("Unexpected virtual selected parent blue score. Want: %d, got: %d",
				expectedBlueScore, blueScoreChangedNotification.VirtualSelectedParentBlueScore)
		}
		// Virtual's DAA score is the number of blocks in its past: genesis and every mined block. On this single
		// chain that is one more than its selected parent's blue score.
		daaScoreChangedNotification := <-onVirtualDaaScoreChangedChan
		expectedDAAScore := expectedBlueScore + 1
		if daaScoreChangedNotification.VirtualDaaScore != expectedDAAScore {
			t.Fatalf("Unexpected virtual DAA score. Want: %d, got: %d",
				expectedDAAScore, daaScoreChangedNotification.VirtualDaaScore)
		}
	}

	// Make sure that the blue score after all that mining is as expected
	response, err = qdag.rpcClient.GetVirtualSelectedParentBlueScore()
	if err != nil {
		t.Fatalf("Error getting virtual selected parent blue score: %s", err)
	}
	if response.BlueScore != blockAmountToMine {
		t.Fatalf("Unexpected virtual selected parent blue score. Want: %d, got: %d",
			blockAmountToMine, response.BlueScore)
	}
}
