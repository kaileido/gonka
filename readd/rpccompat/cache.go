package rpccompat

import (
	"context"
	"errors"
	"net/http"
	"net/http/httputil"
	"net/url"
	"strconv"

	"github.com/cometbft/cometbft/libs/log"
	ctypes "github.com/cometbft/cometbft/rpc/core/types"
	rpcserver "github.com/cometbft/cometbft/rpc/jsonrpc/server"
	rpctypes "github.com/cometbft/cometbft/rpc/jsonrpc/types"

	"github.com/productscience/inference/stream/streamv1"

	"readd/derive"
	"readd/store"
)

// CacheHeader says how a response was produced: CacheHit from readd's store, CacheMiss when readd could have answered the path but does not hold the height, CachePass for a path it never answers.
const CacheHeader = "X-Readd-Cache"

// HeightHeader names the height a CacheHit answer was built from.
const HeightHeader = "X-Readd-Height"

// The values of CacheHeader.
const (
	CacheHit  = "hit"
	CacheMiss = "miss"
	CachePass = "pass"
)

const (
	blockResultsPath = "/block_results"
	heightParameter  = "height"
)

// Cache answers /block_results for a held height from the store and forwards every other request to the node unchanged.
type Cache struct {
	store   *store.Store
	forward *httputil.ReverseProxy
	hits    http.Handler
}

// NewCache returns the cache in front of the node RPC at upstream.
func NewCache(heldStore *store.Store, upstream *url.URL) *Cache {
	cache := &Cache{store: heldStore}
	cache.forward = &httputil.ReverseProxy{
		Rewrite: func(request *httputil.ProxyRequest) { request.SetURL(upstream) },
		ModifyResponse: func(response *http.Response) error {
			status, _ := response.Request.Context().Value(statusKey{}).(string)
			response.Header.Set(CacheHeader, status)
			return nil
		},
		ErrorHandler: func(writer http.ResponseWriter, request *http.Request, err error) {
			status, _ := request.Context().Value(statusKey{}).(string)
			writer.Header().Set(CacheHeader, status)
			http.Error(writer, "the node RPC is unreachable: "+err.Error(), http.StatusBadGateway)
		},
	}
	mux := http.NewServeMux()
	rpcserver.RegisterRPCFuncs(mux, map[string]*rpcserver.RPCFunc{
		"block_results": rpcserver.NewRPCFunc(cache.blockResults, heightParameter),
	}, log.NewNopLogger())
	cache.hits = mux
	return cache
}

// ServeHTTP serves held block results and forwards the rest.
func (cache *Cache) ServeHTTP(writer http.ResponseWriter, request *http.Request) {
	status := CachePass
	if request.Method == http.MethodGet && request.URL.Path == blockResultsPath {
		height, err := strconv.ParseInt(request.URL.Query().Get(heightParameter), 10, 64)
		if err == nil && height > 0 {
			status = CacheMiss
			if block, err := cache.store.ReadBlock(height); err == nil {
				writer.Header().Set(CacheHeader, CacheHit)
				writer.Header().Set(HeightHeader, strconv.FormatInt(height, 10))
				cache.hits.ServeHTTP(writer, request.WithContext(context.WithValue(request.Context(), blockKey{}, block)))
				return
			}
		}
	}
	cache.forward.ServeHTTP(writer, request.WithContext(context.WithValue(request.Context(), statusKey{}, status)))
}

type statusKey struct{}

// blockKey carries the block the cache read once for the request into blockResults.
type blockKey struct{}

var errBlockNotHeld = errors.New("height is not held")

func (cache *Cache) blockResults(rpcContext *rpctypes.Context, height int64) (*ctypes.ResultBlockResults, error) {
	block, found := rpcContext.Context().Value(blockKey{}).(*streamv1.BlockFrame)
	if !found {
		return nil, errBlockNotHeld
	}
	response, err := derive.DecodeFinalize(block)
	if err != nil {
		return nil, err
	}
	return &ctypes.ResultBlockResults{
		Height:                height,
		TxsResults:            response.TxResults,
		FinalizeBlockEvents:   response.Events,
		ValidatorUpdates:      response.ValidatorUpdates,
		ConsensusParamUpdates: response.ConsensusParamUpdates,
		AppHash:               response.AppHash,
	}, nil
}
