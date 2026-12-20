// Package v1compat is the one place that turns a value into a /v1 response body.
// See common/queryapi/docs/README.md.
package v1compat

import (
	"bytes"
	"encoding/json"
	"fmt"

	cryptotypes "github.com/cometbft/cometbft/proto/tendermint/crypto"
	cmtproto "github.com/cometbft/cometbft/proto/tendermint/types"
	comettypes "github.com/cometbft/cometbft/types"
	"github.com/cosmos/cosmos-sdk/client/grpc/cmtservice"
	"github.com/labstack/echo/v4"
)

// prettyIndent is the indent Echo uses for ?pretty and for a server in debug mode.
const prettyIndent = "  "

// Encode returns the compact JSON of value with the trailing newline Echo's JSON response writes.
func Encode(value any) ([]byte, error) {
	var body bytes.Buffer
	if err := json.NewEncoder(&body).Encode(value); err != nil {
		return nil, err
	}
	return body.Bytes(), nil
}

// Indent re-indents an encoded body the way Echo does for ?pretty.
func Indent(body []byte) ([]byte, error) {
	var indented bytes.Buffer
	if err := json.Indent(&indented, body, "", prettyIndent); err != nil {
		return nil, err
	}
	return indented.Bytes(), nil
}

// Write answers with the JSON of value, byte for byte what Echo's ctx.JSON writes.
func Write(ctx echo.Context, status int, value any) error {
	body, err := Encode(value)
	if err != nil {
		return err
	}
	return WriteEncoded(ctx, status, body)
}

// Indented reports whether the response to ctx is indented: the request asks with ?pretty or the server runs in debug mode.
func Indented(ctx echo.Context) bool {
	_, pretty := ctx.QueryParams()["pretty"]
	return pretty || ctx.Echo().Debug
}

// WriteEncoded answers with an already encoded body, indented when the request asks for it or the server runs in debug mode.
func WriteEncoded(ctx echo.Context, status int, body []byte) error {
	if Indented(ctx) {
		indented, err := Indent(body)
		if err != nil {
			return err
		}
		body = indented
	}
	return ctx.Blob(status, echo.MIMEApplicationJSON, body)
}

// CometBlock converts a block the way legacy dapi returned it: the native comet type with numeric heights and hex hashes.
// A ValidateBasic failure is ignored on purpose; the block is returned when it was converted at all.
func CometBlock(block *cmtproto.Block) (*comettypes.Block, error) {
	converted, err := comettypes.BlockFromProto(block)
	if converted == nil {
		return nil, fmt.Errorf("convert block: %w", err)
	}
	return converted, nil
}

// ProofOps converts query proof ops to the comet crypto type through their JSON form, the type and shape legacy dapi returned.
// It returns nil when the ops are absent or do not convert.
func ProofOps(ops *cmtservice.ProofOps) *cryptotypes.ProofOps {
	if ops == nil {
		return nil
	}
	encoded, err := json.Marshal(ops)
	if err != nil {
		return nil
	}
	var converted cryptotypes.ProofOps
	if err := json.Unmarshal(encoded, &converted); err != nil {
		return nil
	}
	return &converted
}
