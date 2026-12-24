package v1compat

import (
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/cosmos/cosmos-sdk/client/grpc/cmtservice"
	"github.com/labstack/echo/v4"
	"github.com/stretchr/testify/require"
)

// sampleValue has an empty list, a null, a nested list and characters that JSON encoders escape.
func sampleValue() map[string]any {
	return map[string]any{"empty": []int{}, "none": nil, "list": []string{"<a&b>"}, "number": int64(1 << 60)}
}

func serveWith(t *testing.T, debug bool, target string, handler echo.HandlerFunc) *httptest.ResponseRecorder {
	t.Helper()
	router := echo.New()
	router.Debug = debug
	router.GET("/sample", handler)
	recorder := httptest.NewRecorder()
	router.ServeHTTP(recorder, httptest.NewRequest(http.MethodGet, target, nil))
	return recorder
}

// Test flow:
//  1. Answer the same value with Write and with Echo's ctx.JSON for a plain request, ?pretty and a server in debug mode.
//  2. Expect the same status, Content-Type and body bytes from both.
func TestWriteMatchesEchoJSON(t *testing.T) {
	cases := []struct {
		name   string
		debug  bool
		target string
	}{
		{"plain", false, "/sample"},
		{"pretty", false, "/sample?pretty"},
		{"debug", true, "/sample"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			want := serveWith(t, c.debug, c.target, func(ctx echo.Context) error { return ctx.JSON(http.StatusOK, sampleValue()) })
			got := serveWith(t, c.debug, c.target, func(ctx echo.Context) error { return Write(ctx, http.StatusOK, sampleValue()) })

			require.Equal(t, want.Code, got.Code)
			require.Equal(t, want.Header().Get(echo.HeaderContentType), got.Header().Get(echo.HeaderContentType))
			require.Equal(t, want.Body.String(), got.Body.String())
		})
	}
}

// Test flow:
//  1. Encode a value Echo cannot encode, a channel.
//  2. Expect Write to return the error, so the client gets Echo's 500 and no partial value.
func TestWriteReturnsEncodeErrorBeforeAnyByte(t *testing.T) {
	recorder := serveWith(t, false, "/sample", func(ctx echo.Context) error { return Write(ctx, http.StatusOK, make(chan int)) })

	require.Equal(t, http.StatusInternalServerError, recorder.Code)
	require.JSONEq(t, `{"message":"Internal Server Error"}`, recorder.Body.String())
}

// Test flow:
//  1. Convert nil proof ops and proof ops with one operation.
//  2. Expect nil for the first and the operation's type, key and data for the second.
func TestProofOpsKeepTheOperations(t *testing.T) {
	require.Nil(t, ProofOps(nil))

	converted := ProofOps(&cmtservice.ProofOps{Ops: []cmtservice.ProofOp{{Type: "iavl:v", Key: []byte("key"), Data: []byte("data")}}})

	require.NotNil(t, converted)
	require.Len(t, converted.Ops, 1)
	require.Equal(t, "iavl:v", converted.Ops[0].Type)
	require.Equal(t, []byte("key"), converted.Ops[0].Key)
	require.Equal(t, []byte("data"), converted.Ops[0].Data)
}
