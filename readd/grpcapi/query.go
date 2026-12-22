package grpcapi

import (
	"context"
	"errors"
	"fmt"
	"strconv"

	"google.golang.org/grpc"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/metadata"
	"google.golang.org/grpc/status"

	storetypes "github.com/cosmos/cosmos-sdk/store/v2/types"
	"github.com/cosmos/cosmos-sdk/x/feegrant"

	inferencetypes "github.com/productscience/inference/x/inference/types"

	"readd/freshness"
	"readd/index"
	"readd/shadow"
	"readd/store"
)

// heightHeader carries the requested height to the node and the answered one back.
const heightHeader = "x-cosmos-block-height"

// openView returns the index as it answers this call: it must be close enough to the node, and the requested height absent, 0 or the index marker.
func openView(ctx context.Context, held *store.Store, monitor *freshness.Monitor, name string) (*store.View, error) {
	requested := int64(0)
	if incoming, ok := metadata.FromIncomingContext(ctx); ok {
		if values := incoming.Get(heightHeader); len(values) > 0 {
			height, err := strconv.ParseInt(values[0], 10, 64)
			if err != nil || height < 0 {
				return nil, status.Errorf(codes.InvalidArgument, "%s %q is not a height", heightHeader, values[0])
			}
			requested = height
		}
	}
	view, err := held.View(name)
	if errors.Is(err, store.ErrIndexNotReady) {
		return nil, status.Errorf(codes.Unavailable, "%s index is not ready", name)
	}
	if err != nil {
		return nil, status.Error(codes.Internal, err.Error())
	}
	if err := monitor.Check(name, view.Height); err != nil {
		_ = view.Close()
		return nil, status.Error(codes.Unavailable, err.Error())
	}
	if requested != 0 && requested != view.Height {
		_ = view.Close()
		return nil, status.Errorf(codes.OutOfRange, "height %d is not served, the %s index is at %d", requested, name, view.Height)
	}
	if err := grpc.SetHeader(ctx, metadata.Pairs(heightHeader, strconv.FormatInt(view.Height, 10))); err != nil {
		_ = view.Close()
		return nil, status.Error(codes.Internal, err.Error())
	}
	return view, nil
}

// FeegrantQuery answers cosmos.feegrant.v1beta1.Query/AllowancesByGranter from the granter index.
type FeegrantQuery struct {
	feegrant.UnimplementedQueryServer
	Store     *store.Store
	Freshness *freshness.Monitor
	Shadow    *shadow.Shadow
}

// AllowancesByGranter answers what the node answers at the index height, errors of the address and the pagination included.
func (query *FeegrantQuery) AllowancesByGranter(ctx context.Context, request *feegrant.QueryAllowancesByGranterRequest) (*feegrant.QueryAllowancesByGranterResponse, error) {
	view, err := openView(ctx, query.Store, query.Freshness, index.Feegrant.Name)
	if err != nil {
		return nil, err
	}
	defer func() { _ = view.Close() }()
	granter, err := index.Addresses.StringToBytes(request.Granter)
	if err != nil {
		return nil, err
	}
	grants, page, err := paginateGrants(view, granter, request.Pagination)
	if err != nil {
		return nil, status.Error(codes.Internal, err.Error())
	}
	response := &feegrant.QueryAllowancesByGranterResponse{Allowances: grants, Pagination: page}
	method, _ := grpc.Method(ctx)
	query.Shadow.Offer(method, request, response, view.Height)
	return response, nil
}

// InferenceQuery answers inference.inference.Query/EpochPerformanceSummary from the epoch index.
type InferenceQuery struct {
	inferencetypes.UnimplementedQueryServer
	Store     *store.Store
	Freshness *freshness.Monitor
	Shadow    *shadow.Shadow
}

// EpochPerformanceSummary answers every summary of the epoch in the node's order.
func (query *InferenceQuery) EpochPerformanceSummary(ctx context.Context, request *inferencetypes.QueryEpochPerformanceSummaryByEpochRequest) (*inferencetypes.QueryEpochPerformanceSummaryByEpochResponse, error) {
	view, err := openView(ctx, query.Store, query.Freshness, index.EpochSummaries.Name)
	if err != nil {
		return nil, err
	}
	defer func() { _ = view.Close() }()
	summaries, err := epochSummaries(view, request.EpochIndex)
	if err != nil {
		return nil, status.Error(codes.Internal, err.Error())
	}
	response := &inferencetypes.QueryEpochPerformanceSummaryByEpochResponse{EpochPerformanceSummary: summaries}
	method, _ := grpc.Method(ctx)
	query.Shadow.Offer(method, request, response, view.Height)
	return response, nil
}

func epochSummaries(view *store.View, epoch uint64) (summaries []inferencetypes.EpochPerformanceSummary, err error) {
	prefix := index.EpochSummariesOf(epoch)
	iterator, err := view.Iterator(prefix, storetypes.PrefixEndBytes(prefix))
	if err != nil {
		return nil, err
	}
	defer func() { err = errors.Join(err, iterator.Close()) }()
	for valid := iterator.First(); valid; valid = iterator.Next() {
		var summary inferencetypes.EpochPerformanceSummary
		if err := summary.Unmarshal(iterator.Value()); err != nil {
			return nil, fmt.Errorf("unmarshal an indexed summary: %w", err)
		}
		summaries = append(summaries, summary)
	}
	return summaries, iterator.Error()
}
