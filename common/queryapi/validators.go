package queryapi

import (
	"context"
	"fmt"

	"github.com/cosmos/cosmos-sdk/client/grpc/cmtservice"
	"github.com/cosmos/cosmos-sdk/types/query"
)

const (
	// validatorPageSize is the largest page the SDK serves; a larger Limit is silently cut to it.
	validatorPageSize = 100
	// maxValidatorSetSize is ten times the active set and bounds the memory one request can pin; a larger set is an error.
	maxValidatorSetSize = 1000
)

// validatorSetAtHeight reads every page of the validator set at height.
// The SDK pages by offset and reports only Total, never NextKey, and rejects a page past the end, so the loop stops on Total or a short page.
func (h *Handlers) validatorSetAtHeight(ctx context.Context, height int64) ([]*cmtservice.Validator, error) {
	return validatorSetAt(ctx, h.chain, height)
}

// validatorSetAt is validatorSetAtHeight over any chain client.
func validatorSetAt(ctx context.Context, c ChainClient, height int64) ([]*cmtservice.Validator, error) {
	var validators []*cmtservice.Validator
	for offset := uint64(0); ; offset += validatorPageSize {
		resp, err := c.CometServiceClient().GetValidatorSetByHeight(ctx, &cmtservice.GetValidatorSetByHeightRequest{
			Height:     height,
			Pagination: &query.PageRequest{Offset: offset, Limit: validatorPageSize},
		})
		if err != nil {
			return nil, err
		}
		validators = append(validators, resp.Validators...)

		total := resp.Pagination.GetTotal()
		if total > maxValidatorSetSize || len(validators) > maxValidatorSetSize {
			return nil, fmt.Errorf("validator set at height %d exceeds %d validators", height, maxValidatorSetSize)
		}
		if len(resp.Validators) < validatorPageSize || (total > 0 && uint64(len(validators)) >= total) {
			return validators, nil
		}
	}
}
