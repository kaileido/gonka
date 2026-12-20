package queryapitest

import (
	"context"
	"net"
	"net/http"
	"sync"
	"testing"

	inferencetypes "github.com/productscience/inference/x/inference/types"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"google.golang.org/grpc"
	"google.golang.org/grpc/credentials/insecure"
	"google.golang.org/grpc/test/bufconn"

	"common/observability"
	"common/queryapi"
)

// Test flow:
//  1. Serve the participants scan over bufconn behind an ObservedConn.
//  2. Call GetParticipants with a node read counter in the request context.
//  3. Expect both pages of the scan to be credited to the counter, although the shared read runs it on a context cut loose from the request's cancellation.
func TestGetParticipants_SharedLoadKeepsTheRequestsNodeReadCounter(t *testing.T) {
	lis := bufconn.Listen(1 << 20)
	server := grpc.NewServer()
	inferencetypes.RegisterQueryServer(server, newCountingParticipantsServer())
	go func() { _ = server.Serve(lis) }()
	conn, err := grpc.NewClient("passthrough://bufnet",
		grpc.WithContextDialer(func(ctx context.Context, _ string) (net.Conn, error) { return lis.DialContext(ctx) }),
		grpc.WithTransportCredentials(insecure.NewCredentials()),
	)
	require.NoError(t, err)
	t.Cleanup(func() { server.Stop(); _ = lis.Close(); _ = conn.Close() })
	h := queryapi.NewHandlers(&fakeChain{
		inferenceQC: inferencetypes.NewQueryClient(observability.NewObservedConn(conn)),
	})

	var mu sync.Mutex
	reads := map[string]int{}
	ctx, rec := echoContext(t, http.MethodGet, "/v1/participants")
	counted := observability.WithNodeReadCounter(ctx.Request().Context(), func(method string) {
		mu.Lock()
		defer mu.Unlock()
		reads[method]++
	})
	ctx.SetRequest(ctx.Request().WithContext(counted))

	require.NoError(t, h.GetParticipants(ctx))
	require.Equal(t, http.StatusOK, rec.Code)

	mu.Lock()
	defer mu.Unlock()
	assert.Equal(t, 2, reads["ParticipantsWithBalances"], "one scan is two pages; reads: %v", reads)
}
