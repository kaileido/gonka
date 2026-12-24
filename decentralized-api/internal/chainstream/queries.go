package chainstream

import (
	"common/queryapi/docs"

	abci "github.com/cometbft/cometbft/abci/types"
	sdkerrors "github.com/cosmos/cosmos-sdk/types/errors"
	"github.com/productscience/inference/x/inference/types"
)

const (
	methodEpochInfo              = "/inference.inference.Query/EpochInfo"
	methodParams                 = "/inference.inference.Query/Params"
	methodApprovedVersions       = "/inference.inference.Query/DevshardApprovedVersions"
	methodOpenChallenges         = "/inference.inference.Query/OpenPoCChallenges"
	methodPreservedNodesSnapshot = "/inference.inference.Query/PreservedNodesSnapshot"
	methodPartialUpgrades        = "/inference.inference.Query/PartialUpgradeAll"
	methodEpochGroupData         = "/inference.inference.Query/EpochGroupData"
	methodCurrentPlan            = "/cosmos.upgrade.v1beta1.Query/CurrentPlan"
)

// queryPrefixes lists the keys each reusable query reads. TestPrefixTableCoversEachQuery compares it with the keepers.
var queryPrefixes = map[docs.DocKind][]docs.Dep{
	methodEpochInfo: inferenceKeys(
		types.EpochsPrefix.Bytes(), types.EffectiveEpochIndexPrefix.Bytes(), types.ActiveConfirmationPoCEventPrefix.Bytes(), types.ParamsKey,
	),
	methodParams:                 inferenceKeys(types.ParamsKey),
	methodApprovedVersions:       inferenceKeys(types.DevshardApprovedVersionsPrefix.Bytes()),
	methodOpenChallenges:         inferenceKeys(types.PoCChallengePrefix.Bytes()),
	methodPreservedNodesSnapshot: inferenceKeys(types.PreservedNodesSnapshotPrefix.Bytes()),
	methodPartialUpgrades:        inferenceKeys(types.PartialUpgradePrefix.Bytes()),
	methodEpochGroupData:         inferenceKeys(types.EpochGroupDataPrefix.Bytes()),
	methodCurrentPlan:            {{Store: docs.UpgradeStore}},
}

func inferenceKeys(prefixes ...[]byte) []docs.Dep {
	deps := make([]docs.Dep, 0, len(prefixes))
	for _, prefix := range prefixes {
		deps = append(deps, docs.Dep{Store: types.StoreKey, Prefix: prefix})
	}
	return deps
}

// reusable reports whether answer stays true until one of its keys is written.
// An open challenge also depends on the current height, and an epoch that does not exist yet is an answer too.
func reusable(method string, answer abci.ResponseQuery) bool {
	if method == methodEpochGroupData && answer.Codespace == sdkerrors.RootCodespace && answer.Code == sdkerrors.ErrKeyNotFound.ABCICode() {
		return true
	}
	return answer.IsOK() && (method != methodOpenChallenges || len(answer.Value) == 0)
}

// atHeight returns answer as given at height, which EpochInfo repeats in its body.
func atHeight(method string, answer abci.ResponseQuery, height int64) (abci.ResponseQuery, error) {
	answer.Height = height
	if method != methodEpochInfo {
		return answer, nil
	}
	var info types.QueryEpochInfoResponse
	if err := info.Unmarshal(answer.Value); err != nil {
		return abci.ResponseQuery{}, err
	}
	info.BlockHeight = height
	value, err := info.Marshal()
	answer.Value = value
	return answer, err
}
