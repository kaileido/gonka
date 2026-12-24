package keeper_test

import (
	"reflect"
	"testing"

	"github.com/productscience/inference/x/inference/keeper"
	"github.com/stretchr/testify/require"
)

// Test flow:
// 1. List the Msg handlers whose body lives in the ops unit.
// 2. Look each one up on keeper.Keeper.
// 3. Require none of them: a Keeper method that runs the body would skip the msgServer permission check.
func TestKeeperDoesNotExposeOpsMsgBodies(t *testing.T) {
	opsMsgHandlers := []string{
		"ScheduleMaintenance",
		"CancelMaintenance",
		"AddParticipantsToAllowList",
		"RemoveParticipantsFromAllowList",
		"SubmitHardwareDiff",
		"CreatePartialUpgrade",
		"SubmitNewParticipant",
		"SubmitNewUnfundedParticipant",
	}
	keeperType := reflect.TypeOf(keeper.Keeper{})

	for _, name := range opsMsgHandlers {
		_, exposed := keeperType.MethodByName(name)
		require.Falsef(t, exposed, "keeper.Keeper.%s runs a Msg body without the permission check", name)
	}
}
