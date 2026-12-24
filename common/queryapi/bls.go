package queryapi

import (
	"context"
	"encoding/hex"
	"fmt"
	"net/http"

	"github.com/labstack/echo/v4"
	blstypes "github.com/productscience/inference/x/bls/types"
	blst "github.com/supranational/blst/bindings/go"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"

	"common/queryapi/gen"
	"common/queryapi/v1compat"
)

// decompressG1To128 converts a 48-byte compressed G1 point into a 128-byte
// uncompressed format. Format: (X, Y) each as a 64-byte big-endian limb.
func decompressG1To128(sig []byte) ([]byte, error) {
	if len(sig) != 48 {
		return nil, fmt.Errorf("invalid signature length: expected 48, got %d", len(sig))
	}
	p := new(blst.P1Affine).Uncompress(sig)
	if p == nil {
		return nil, fmt.Errorf("failed to uncompress G1 point")
	}
	if !p.SigValidate(true) {
		return nil, fmt.Errorf("invalid G1 signature")
	}
	raw := p.Serialize() // [X(48), Y(48)]
	out := make([]byte, 128)
	copy(out[16:64], raw[0:48])
	copy(out[64+16:128], raw[48:96])
	return out, nil
}

// decompressG2To256 converts a 96-byte compressed G2 point into a 256-byte
// uncompressed format. Format: (X.c0, X.c1, Y.c0, Y.c1) each as a 64-byte
// big-endian limb.
func decompressG2To256(key []byte) ([]byte, error) {
	if len(key) != 96 {
		return nil, fmt.Errorf("invalid G2 key length: expected 96, got %d", len(key))
	}
	p := new(blst.P2Affine).Uncompress(key)
	if p == nil {
		return nil, fmt.Errorf("failed to uncompress G2 point")
	}
	if !p.KeyValidate() {
		return nil, fmt.Errorf("invalid G2 public key")
	}
	raw := p.Serialize() // [X.c1(48), X.c0(48), Y.c1(48), Y.c0(48)] — IETF order
	out := make([]byte, 256)
	copy(out[0*64+16:1*64], raw[48:96])   // X.c0
	copy(out[1*64+16:2*64], raw[0:48])    // X.c1
	copy(out[2*64+16:3*64], raw[144:192]) // Y.c0
	copy(out[3*64+16:4*64], raw[96:144])  // Y.c1
	return out, nil
}

// See: decentralized-api/internal/server/public/bls_handlers.go:17
func (h *Handlers) GetBLSEpoch(ctx echo.Context, id uint64) error {
	response, err := buildBLSEpoch(ctx.Request().Context(), h.chain, id)
	if err != nil {
		return err
	}
	return v1compat.Write(ctx, http.StatusOK, response)
}

func buildBLSEpoch(reqCtx context.Context, c ChainClient, id uint64) (gen.BLSEpochResponse, error) {
	res, err := c.BLSQueryClient().EpochBLSData(reqCtx, &blstypes.QueryEpochBLSDataRequest{EpochId: id})
	if err != nil {
		return gen.BLSEpochResponse{}, echo.NewHTTPError(http.StatusInternalServerError, "Failed to query BLS epoch data: "+err.Error()).SetInternal(err)
	}

	var uncompressedG2 []byte
	if len(res.EpochData.GroupPublicKey) == 96 {
		uncompressedG2, _ = decompressG2To256(res.EpochData.GroupPublicKey)
	}

	var uncompressedValSig []byte
	if len(res.EpochData.ValidationSignature) == 48 {
		uncompressedValSig, _ = decompressG1To128(res.EpochData.ValidationSignature)
	}

	// Integers as JSON numbers, enums as names (not protojson string ints,
	// and not encoding/json enum ints).
	epochData, err := v1compat.ProtoAPI(&res.EpochData)
	if err != nil {
		return gen.BLSEpochResponse{}, echo.NewHTTPError(http.StatusInternalServerError, "Failed to encode BLS epoch data: "+err.Error())
	}
	return gen.BLSEpochResponse{
		EpochData:                          epochData,
		GroupPublicKeyUncompressed256:      uncompressedG2,
		ValidationSignatureUncompressed128: uncompressedValSig,
	}, nil
}

// See: decentralized-api/internal/server/public/bls_handlers.go:17
func (h *Handlers) GetBLSEpochs(ctx echo.Context, id uint64) error {
	return h.GetBLSEpoch(ctx, id)
}

// Ported from decentralized-api/internal/server/public/bls_handlers.go:51
// Changes:
//   - Not-found detection uses gRPC status code (codes.NotFound) instead of string matching on err.Error().
func (h *Handlers) GetBLSSignature(ctx echo.Context, requestId string) error {
	requestIDBytes, err := hex.DecodeString(requestId)
	if err != nil {
		return echo.NewHTTPError(http.StatusBadRequest, "Invalid request ID format (must be hex-encoded)")
	}
	signature, err := buildBLSSignature(ctx.Request().Context(), h.chain, requestIDBytes)
	if err != nil {
		return err
	}
	if !signature.found {
		// Match 0.2.14 wire shape (omitempty on gen.BLSSignatureResponse would emit {}).
		return v1compat.Write(ctx, http.StatusOK, map[string]any{"signing_request": nil})
	}
	return v1compat.Write(ctx, http.StatusOK, map[string]any{
		"signing_request":            signature.request,
		"uncompressed_signature_128": signature.uncompressed,
	})
}

// blsSignature is what a signing request lookup found: nothing, or the request and, once it completed, its uncompressed signature.
type blsSignature struct {
	found        bool
	request      gen.RawProtoJson
	uncompressed []byte
}

// buildBLSSignature reads the signing request requestID; its errors are HTTP errors.
func buildBLSSignature(ctx context.Context, c ChainClient, requestID []byte) (blsSignature, error) {
	res, err := c.BLSQueryClient().SigningStatus(ctx, &blstypes.QuerySigningStatusRequest{RequestId: requestID})
	if err != nil {
		if status.Code(err) == codes.NotFound {
			return blsSignature{}, nil
		}
		return blsSignature{}, echo.NewHTTPError(http.StatusInternalServerError, "Failed to query BLS signature data: "+err.Error())
	}

	var uncompressedSig []byte
	if res != nil && res.SigningRequest.Status == blstypes.ThresholdSigningStatus_THRESHOLD_SIGNING_STATUS_COMPLETED {
		sig := res.SigningRequest.FinalSignature
		if len(sig) == 48 {
			uncompressedSig, _ = decompressG1To128(sig)
		}
	}

	sigReq, err := v1compat.ProtoAPI(&res.SigningRequest)
	if err != nil {
		return blsSignature{}, echo.NewHTTPError(http.StatusInternalServerError, "Failed to encode BLS signing request: "+err.Error())
	}
	return blsSignature{found: true, request: sigReq, uncompressed: uncompressedSig}, nil
}
