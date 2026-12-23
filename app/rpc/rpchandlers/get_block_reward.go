package rpchandlers

import (
	"time"

	"github.com/QuantumDAG/QDAG/v2/app/appmessage"
	"github.com/QuantumDAG/QDAG/v2/app/rpc/rpccontext"
	"github.com/QuantumDAG/QDAG/v2/domain/consensus/processes/coinbasemanager"
	"github.com/QuantumDAG/QDAG/v2/infrastructure/network/netadapter/router"
)

// HandleGetBlockReward handles the respectively named RPC command
func HandleGetBlockReward(context *rpccontext.Context, _ *router.Router, _ appmessage.Message) (appmessage.Message, error) {
	params := context.Config.ActiveNetParams
	daaScore, err := context.Domain.Consensus().GetVirtualDAAScore()
	if err != nil {
		return nil, err
	}
	response := &appmessage.GetBlockRewardResponseMessage{
		BlockReward:     coinbasemanager.BlockSubsidy(params, daaScore),
		VirtualDAAScore: daaScore,
	}
	if nextDAAScore, nextReward, exists := coinbasemanager.NextBlockSubsidyChange(params, daaScore); exists {
		response.NextRewardDAAScore, response.NextBlockReward = nextDAAScore, nextReward
		milliseconds := int64(nextDAAScore-daaScore) * params.TargetTimePerBlock.Milliseconds()
		response.NextRewardTimestamp = time.Now().UnixMilli() + milliseconds
	}
	return response, nil
}
