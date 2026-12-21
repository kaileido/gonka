package grpcapi

import (
	"context"
	"errors"
	"strconv"

	"google.golang.org/grpc"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/metadata"
	"google.golang.org/grpc/status"

	"github.com/cosmos/cosmos-sdk/x/feegrant"

	"readd/index"
	"readd/store"
)

// heightHeader carries the requested height to the node and the answered one back.
const heightHeader = "x-cosmos-block-height"

// openView returns the index as it answers this call: the requested height must be absent, 0 or the index marker.
func openView(ctx context.Context, held *store.Store, name string) (*store.View, error) {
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
	Store *store.Store
}

// AllowancesByGranter answers what the node answers at the index height, errors of the address and the pagination included.
func (query *FeegrantQuery) AllowancesByGranter(ctx context.Context, request *feegrant.QueryAllowancesByGranterRequest) (*feegrant.QueryAllowancesByGranterResponse, error) {
	view, err := openView(ctx, query.Store, index.Feegrant.Name)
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
	return &feegrant.QueryAllowancesByGranterResponse{Allowances: grants, Pagination: page}, nil
}
