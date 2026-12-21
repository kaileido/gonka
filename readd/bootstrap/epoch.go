package bootstrap

import (
	"context"
	"fmt"

	sdkquery "github.com/cosmos/cosmos-sdk/types/query"

	inferencetypes "github.com/productscience/inference/x/inference/types"

	"readd/index"
)

const epochSummariesPath = "/inference.inference.Query/EpochPerformanceSummaryAll"

// EpochSummaries reads every epoch performance summary.
var EpochSummaries = Source{Definition: index.EpochSummaries, crawl: crawlEpochSummaries}

func crawlEpochSummaries(ctx context.Context, query queryFunc, seed func([]index.Op) error) error {
	var next []byte
	for {
		response := &inferencetypes.QueryAllEpochPerformanceSummaryResponse{}
		if err := query(ctx, epochSummariesPath, &inferencetypes.QueryAllEpochPerformanceSummaryRequest{Pagination: &sdkquery.PageRequest{Key: next, Limit: pageLimit}}, response); err != nil {
			return err
		}
		var ops []index.Op
		for position := range response.EpochPerformanceSummary {
			summary := &response.EpochPerformanceSummary[position]
			participant, err := index.Addresses.StringToBytes(summary.ParticipantId)
			if err != nil {
				return fmt.Errorf("participant %q: %w", summary.ParticipantId, err)
			}
			value, err := summary.Marshal()
			if err != nil {
				return fmt.Errorf("marshal the summary of %s in epoch %d: %w", summary.ParticipantId, summary.EpochIndex, err)
			}
			entries, err := index.EpochSummaryEntries(participant, summary.EpochIndex, value, false)
			if err != nil {
				return err
			}
			ops = append(ops, entries...)
		}
		if err := seed(ops); err != nil {
			return err
		}
		if response.Pagination == nil || len(response.Pagination.NextKey) == 0 {
			return nil
		}
		next = response.Pagination.NextKey
	}
}
