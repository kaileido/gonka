package keeper

import (
	"encoding/binary"
	"fmt"

	"github.com/cosmos/cosmos-sdk/runtime"
	"github.com/cosmos/cosmos-sdk/store/v2/prefix"
	sdk "github.com/cosmos/cosmos-sdk/types"

	"github.com/productscience/inference/x/bls/types"
)

// emitThresholdSigningCompleted emits completion event
func (k Keeper) emitThresholdSigningCompleted(ctx sdk.Context, requestID []byte, epochID uint64, finalSignature []byte, participatingSlots uint32) error {
	return ctx.EventManager().EmitTypedEvent(&types.EventThresholdSigningCompleted{
		RequestId:          requestID,
		CurrentEpochId:     epochID,
		FinalSignature:     finalSignature,
		ParticipatingSlots: participatingSlots,
	})
}

// emitThresholdSigningFailed emits failure event
func (k Keeper) emitThresholdSigningFailed(ctx sdk.Context, requestID []byte, epochID uint64, reason string) error {
	k.Logger().Error("Threshold signing failed",
		"request_id", fmt.Sprintf("%x", requestID),
		"current_epoch_id", epochID,
		"reason", reason)

	return ctx.EventManager().EmitTypedEvent(&types.EventThresholdSigningFailed{
		RequestId:      requestID,
		CurrentEpochId: epochID,
		Reason:         reason,
	})
}

func (k Keeper) maybeCloseRetryAfterFailedPostProcess(ctx sdk.Context, request *types.ThresholdSigningRequest, reason string) bool {
	cacheCtx, writeCache := ctx.CacheContext()

	closeRetry, err := k.Hooks().AfterThresholdSigningFailed(cacheCtx, request.RequestId, request.CurrentEpochId, reason)
	if err != nil {
		k.Logger().Error("Failed to run threshold signing failure hooks",
			"request_id", fmt.Sprintf("%x", request.RequestId), "error", err)
		return false
	}

	if closeRetry {
		request.Status = types.ThresholdSigningStatus_THRESHOLD_SIGNING_STATUS_CANCELLED
		if err := k.storeThresholdSigningRequest(cacheCtx, request); err != nil {
			k.Logger().Error("Failed to store cancelled threshold signing request",
				"request_id", fmt.Sprintf("%x", request.RequestId), "error", err)
			return false
		}
	}

	writeCache()
	ctx.EventManager().EmitEvents(cacheCtx.EventManager().Events())
	return closeRetry
}

func (k Keeper) runThresholdSigningCompletedPostProcess(ctx sdk.Context, requestID []byte, epochID uint64) error {
	cacheCtx, writeCache := ctx.CacheContext()

	if err := k.Hooks().AfterThresholdSigningCompleted(cacheCtx, requestID, epochID); err != nil {
		return err
	}

	writeCache()
	ctx.EventManager().EmitEvents(cacheCtx.EventManager().Events())
	return nil
}

func (k Keeper) enqueueCompletedPostProcessRetry(ctx sdk.Context, requestID []byte) {
	if len(requestID) == 0 {
		return
	}

	kvStore := k.storeService.OpenKVStore(ctx)
	retryKey := types.CompletedPostProcessRetryKey(requestID)
	if err := kvStore.Set(retryKey, []byte{}); err != nil {
		k.Logger().Error("Failed to enqueue threshold signing completion retry",
			"request_id", fmt.Sprintf("%x", requestID), "error", err)
	}
}

func (k Keeper) finalizeFailedThresholdSigningRequest(
	ctx sdk.Context,
	request *types.ThresholdSigningRequest,
	status types.ThresholdSigningStatus,
	reason string,
) error {
	request.Status = status
	request.FinalSignature = []byte{}
	// Single failure funnel; both storeThresholdSigningRequest calls
	// below (here and via maybeCloseRetryAfterFailedPostProcess) reuse
	// this struct. Sub-keys stay as the submitters' audit trail.
	request.PartialSignatures = nil

	k.removeFromExpirationIndex(ctx, request.DeadlineBlockHeight, request.RequestId)

	if err := k.storeThresholdSigningRequest(ctx, request); err != nil {
		return err
	}

	k.maybeCloseRetryAfterFailedPostProcess(ctx, request, reason)

	return k.emitThresholdSigningFailed(ctx, request.RequestId, request.CurrentEpochId, reason)
}

// removeFromExpirationIndex removes a request from the expiration index
func (k Keeper) removeFromExpirationIndex(ctx sdk.Context, deadlineBlockHeight int64, requestID []byte) {
	kvStore := k.storeService.OpenKVStore(ctx)
	expirationKey := types.ExpirationIndexKey(deadlineBlockHeight, requestID)

	// Delete the expiration index entry (ignore errors as it might not exist)
	_ = kvStore.Delete(expirationKey)
}

const defaultMaxExpiredRequestsPerBlock uint32 = 200
const defaultMaxCompletedPostProcessRetriesPerBlock uint32 = 100

var maxExpiredRequestsPerBlock = defaultMaxExpiredRequestsPerBlock
var maxCompletedPostProcessRetriesPerBlock = defaultMaxCompletedPostProcessRetriesPerBlock

// ProcessThresholdSigningDeadlines processes expired threshold signing requests efficiently using expiration index
func (k Keeper) ProcessThresholdSigningDeadlines(ctx sdk.Context) error {
	currentBlockHeight := ctx.BlockHeight()

	store := runtime.KVStoreAdapter(k.storeService.OpenKVStore(ctx))

	expirationStore := prefix.NewStore(store, types.ExpirationIndexPrefix)

	iterator := expirationStore.Iterator(nil, nil)

	maxToProcess := maxExpiredRequestsPerBlock
	if maxToProcess == 0 {
		maxToProcess = defaultMaxExpiredRequestsPerBlock
	}

	type expiringItem struct {
		deadline int64
		reqID    []byte
	}

	var toProcess []expiringItem
	var badKeys [][]byte
	hasBacklog := false

	for ; iterator.Valid(); iterator.Next() {
		rawKey := iterator.Key()
		deadlineBlockHeight, requestID, err := parseExpirationIndexEntry(rawKey)
		if err != nil {
			k.Logger().Error("Failed to parse expiration index key, scheduling for deletion",
				"raw_key", fmt.Sprintf("%x", rawKey), "error", err)
			badKeys = append(badKeys, append([]byte(nil), rawKey...))

			if uint32(len(toProcess)+len(badKeys)) >= maxToProcess {
				iterator.Next()
				if iterator.Valid() {
					if nextDeadline, _, err := parseExpirationIndexEntry(iterator.Key()); err == nil && nextDeadline <= currentBlockHeight {
						hasBacklog = true
					} else if err != nil {
						hasBacklog = true
					}
				}
				break
			}
			continue
		}

		if deadlineBlockHeight > currentBlockHeight {
			break
		}

		toProcess = append(toProcess, expiringItem{
			deadline: deadlineBlockHeight,
			reqID:    append([]byte(nil), requestID...),
		})

		if uint32(len(toProcess)+len(badKeys)) >= maxToProcess {
			iterator.Next()
			if iterator.Valid() {
				if nextDeadline, _, err := parseExpirationIndexEntry(iterator.Key()); err == nil && nextDeadline <= currentBlockHeight {
					hasBacklog = true
				} else if err != nil {
					hasBacklog = true
				}
			}
			break
		}
	}
	iterator.Close()

	for _, badKey := range badKeys {
		expirationStore.Delete(badKey)
	}

	var expiredCount uint32
	var retriedCount uint32
	var staleIndexCount uint32

	for _, item := range toProcess {
		request, err := k.GetSigningStatus(ctx, item.reqID)
		if err != nil {
			k.Logger().Error("Failed to load threshold signing request for deadline processing",
				"request_id", fmt.Sprintf("%x", item.reqID),
				"deadline_block_height", item.deadline,
				"error", err)
			k.removeFromExpirationIndex(ctx, item.deadline, item.reqID)
			staleIndexCount++
			continue
		}

		if request.Status != types.ThresholdSigningStatus_THRESHOLD_SIGNING_STATUS_COLLECTING_SIGNATURES ||
			request.DeadlineBlockHeight != item.deadline {
			k.removeFromExpirationIndex(ctx, item.deadline, item.reqID)
			staleIndexCount++
			continue
		}

		retried, retryErr := k.maybeAutoRetryThresholdSigningRequest(ctx, request, "deadline expired")
		if retryErr != nil {
			k.Logger().Error("Failed to auto-retry expired threshold signing request, falling back to EXPIRED",
				"request_id", fmt.Sprintf("%x", item.reqID), "error", retryErr)
		} else if retried {
			retriedCount++
			continue
		}

		if err := k.finalizeFailedThresholdSigningRequest(
			ctx,
			request,
			types.ThresholdSigningStatus_THRESHOLD_SIGNING_STATUS_EXPIRED,
			"deadline expired",
		); err != nil {
			k.Logger().Error("Failed to finalize expired threshold signing request",
				"request_id", fmt.Sprintf("%x", item.reqID), "error", err)
			continue
		}

		expiredCount++
	}

	processedDueCount := uint32(len(toProcess) + len(badKeys))
	if processedDueCount > 0 || staleIndexCount > 0 || hasBacklog {
		k.Logger().Info("Processed expired threshold signing requests",
			"block_height", currentBlockHeight,
			"processed_due_count", processedDueCount,
			"expired_count", expiredCount)
		k.Logger().Debug("Threshold signing deadline processing details",
			"retried_count", retriedCount,
			"stale_index_count", staleIndexCount,
			"bad_keys_cleaned", len(badKeys),
			"max_per_block", maxToProcess,
			"has_backlog", hasBacklog)
	}

	return nil
}

func (k Keeper) ProcessCompletedPostProcessRetries(ctx sdk.Context) error {
	store := runtime.KVStoreAdapter(k.storeService.OpenKVStore(ctx))
	retryStore := prefix.NewStore(store, types.CompletedPostProcessRetryPrefix)

	iterator := retryStore.Iterator(nil, nil)

	maxToProcess := maxCompletedPostProcessRetriesPerBlock
	if maxToProcess == 0 {
		maxToProcess = defaultMaxCompletedPostProcessRetriesPerBlock
	}

	var queuedRequestIDs [][]byte
	hasBacklog := false
	for ; iterator.Valid(); iterator.Next() {
		if uint32(len(queuedRequestIDs)) >= maxToProcess {
			hasBacklog = true
			break
		}
		queuedRequestIDs = append(queuedRequestIDs, append([]byte(nil), iterator.Key()...))
	}
	iterator.Close()

	var succeededCount uint32
	var failedCount uint32
	var staleCount uint32

	for _, requestID := range queuedRequestIDs {
		if len(requestID) == 0 {
			retryStore.Delete(requestID)
			staleCount++
			continue
		}

		request, err := k.GetSigningStatus(ctx, requestID)
		if err != nil {
			k.Logger().Error("Failed to load threshold signing request for completion retry",
				"request_id", fmt.Sprintf("%x", requestID), "error", err)
			retryStore.Delete(requestID)
			staleCount++
			continue
		}

		if request.Status != types.ThresholdSigningStatus_THRESHOLD_SIGNING_STATUS_COMPLETED {
			retryStore.Delete(requestID)
			staleCount++
			continue
		}

		if err := k.runThresholdSigningCompletedPostProcess(ctx, request.RequestId, request.CurrentEpochId); err != nil {
			k.Logger().Error("Failed to re-run threshold signing completion hooks",
				"request_id", fmt.Sprintf("%x", requestID), "error", err)
			failedCount++
			continue
		}

		retryStore.Delete(requestID)
		succeededCount++
	}

	processedCount := uint32(len(queuedRequestIDs))
	if processedCount > 0 || hasBacklog {
		k.Logger().Info("Processed threshold signing completion retries",
			"processed_count", processedCount,
			"succeeded_count", succeededCount,
			"failed_count", failedCount,
			"stale_count", staleCount,
			"max_per_block", maxToProcess,
			"has_backlog", hasBacklog)
	}

	return nil
}

func parseExpirationIndexEntry(key []byte) (int64, []byte, error) {
	if len(key) < 8 {
		return 0, nil, fmt.Errorf("invalid expiration index key length: %d", len(key))
	}

	deadlineBlockHeight := int64(binary.BigEndian.Uint64(key[:8]))
	requestID := append([]byte(nil), key[8:]...)
	if len(requestID) == 0 {
		return 0, nil, fmt.Errorf("missing request id in expiration index key")
	}

	return deadlineBlockHeight, requestID, nil
}
