package queryapi

import (
	"context"
	"encoding/base64"
	"encoding/hex"
	"fmt"
	"net/http"
	"regexp"
	"strconv"
	"strings"

	comettypes "github.com/cometbft/cometbft/types"
	"github.com/labstack/echo/v4"

	"common/queryapi/docs"
	"common/queryapi/gen"
	"common/queryapi/v2api"
)

// participantPageDefaultLimit is the page size when the request names none.
const participantPageDefaultLimit = 100

// participantPageMaxLimit is the largest page a request may ask for.
const participantPageMaxLimit = 500

// epochParameterPattern is what the epoch of a participants route may be.
var epochParameterPattern = regexp.MustCompile(`^(current|[1-9][0-9]*)$`)

// cursorSeparator joins the height and the offset in a participants cursor.
const cursorSeparator = ":"

const (
	kindParticipant     docs.DocKind = "participant"
	kindBLSSignature    docs.DocKind = "bls.signature"
	kindExemptionUsage  docs.DocKind = "restrictions.usage"
	kindParticipantPage docs.DocKind = "participants.page"
)

// signedHeader is the block header that carries the app hash a proof is checked against, with the commit that signed it.
type signedHeader struct {
	Header comettypes.Header  `json:"header"`
	Commit *comettypes.Commit `json:"commit"`
}

// epochParticipantsData is the data of /v2/epochs/{epoch}/participants; the proof members are present only when asked for and available.
type epochParticipantsData struct {
	ActiveParticipants      any                       `json:"active_participants"`
	Addresses               []string                  `json:"addresses"`
	ActiveParticipantsBytes string                    `json:"active_participants_bytes"`
	ExcludedParticipants    []gen.ExcludedParticipant `json:"excluded_participants"`
	ProofOps                *gen.RawProtoJson         `json:"proof_ops,omitempty"`
	Validators              []gen.RawProtoJson        `json:"validators,omitempty"`
	SignedHeader            *signedHeader             `json:"signed_header,omitempty"`
}

// epochParticipantsView projects the /v1 value of an epoch's participants into its /v2 data; withProof adds the proof, the validators and the signed header.
func epochParticipantsView(withProof bool) func(source any) any {
	return func(source any) any {
		full := source.(*gen.ActiveParticipantWithProof)
		view := epochParticipantsData{
			ActiveParticipants:      full.ActiveParticipants,
			Addresses:               nonNil(full.Addresses),
			ActiveParticipantsBytes: full.ActiveParticipantsBytes,
			ExcludedParticipants:    nonNil(full.ExcludedParticipants),
		}
		if !withProof {
			return view
		}
		view.ProofOps = full.ProofOps
		view.Validators = full.Validators
		if full.Block != nil {
			if block, ok := (*full.Block).(*comettypes.Block); ok && block != nil && block.LastCommit != nil {
				view.SignedHeader = &signedHeader{Header: block.Header, Commit: block.LastCommit}
			}
		}
		return view
	}
}

func nonNil[T any](items []T) []T {
	if items == nil {
		return []T{}
	}
	return items
}

func (v *V2Handlers) getEpochParticipants(ctx echo.Context) error {
	height, err := v.committedHeight()
	if err != nil {
		return err
	}
	withProof, err := proofParam(ctx)
	if err != nil {
		return err
	}
	epoch := ctx.Param("epoch")
	if !epochParameterPattern.MatchString(epoch) {
		return v2api.NewFailure(http.StatusBadRequest, v2api.CodeInvalidArgument, "epoch must be current or a positive integer")
	}
	doc, err := v.documents.epochParticipantsDocument(ctx.Request().Context(), epoch, height)
	if err != nil {
		return v.readError(err)
	}
	variant := variantPlain
	if withProof {
		variant = variantProof
	}
	return v.serveDocument(ctx, doc, height, variant, epochParticipantsView(withProof))
}

func proofParam(ctx echo.Context) (bool, error) {
	raw := ctx.QueryParam("proof")
	if raw == "" {
		return false, nil
	}
	withProof, err := strconv.ParseBool(raw)
	if err != nil {
		return false, v2api.NewFailure(http.StatusBadRequest, v2api.CodeInvalidArgument, "proof must be true or false")
	}
	return withProof, nil
}

// participantsPage is the data of /v2/participants.
type participantsPage struct {
	Participants []gen.ParticipantDto `json:"participants"`
	NextCursor   string               `json:"next_cursor,omitempty"`
}

func (v *V2Handlers) getParticipants(ctx echo.Context) error {
	height, err := v.committedHeight()
	if err != nil {
		return err
	}
	limit, err := pageLimit(ctx.QueryParam("limit"))
	if err != nil {
		return err
	}
	doc, err := v.documents.participantsDocument(ctx.Request().Context(), height)
	if err != nil {
		return v.readError(err)
	}
	offset, err := pageOffset(ctx.QueryParam("cursor"), doc.Height)
	if err != nil {
		return err
	}
	// The list outlives a block, so its epoch is read at its own height, as its data was.
	epoch, err := v.documents.currentEpochAt(ctx.Request().Context(), doc.Height)
	if err != nil {
		return v.readError(err)
	}
	all := doc.Source.(gen.ParticipantsResponse).Participants
	if offset > len(all) {
		return v2api.NewFailure(http.StatusBadRequest, v2api.CodeInvalidArgument, "cursor is past the last participant")
	}
	end := min(offset+limit, len(all))
	page := participantsPage{Participants: nonNil(all[offset:end:end])}
	if end < len(all) {
		page.NextCursor = encodeCursor(doc.Height, end)
	}
	return v2api.ServeValue(ctx, kindParticipantPage, v2api.Envelope{Height: doc.Height, Epoch: epoch, Data: page})
}

func pageLimit(raw string) (int, error) {
	if raw == "" {
		return participantPageDefaultLimit, nil
	}
	limit, err := strconv.Atoi(raw)
	if err != nil || limit < 1 || limit > participantPageMaxLimit {
		return 0, v2api.NewFailure(http.StatusBadRequest, v2api.CodeInvalidArgument, fmt.Sprintf("limit must be between 1 and %d", participantPageMaxLimit))
	}
	return limit, nil
}

func encodeCursor(height int64, offset int) string {
	return base64.RawURLEncoding.EncodeToString([]byte(strconv.FormatInt(height, 10) + cursorSeparator + strconv.Itoa(offset)))
}

// pageOffset is where the page a cursor names starts; a cursor from another height is refused, because the list it paged through is gone.
func pageOffset(cursor string, height int64) (int, error) {
	if cursor == "" {
		return 0, nil
	}
	invalid := v2api.NewFailure(http.StatusBadRequest, v2api.CodeInvalidArgument, "cursor is not one this server issued")
	decoded, err := base64.RawURLEncoding.DecodeString(cursor)
	if err != nil {
		return 0, invalid
	}
	heightText, offsetText, found := strings.Cut(string(decoded), cursorSeparator)
	cursorHeight, heightErr := strconv.ParseInt(heightText, 10, 64)
	offset, offsetErr := strconv.Atoi(offsetText)
	if !found || heightErr != nil || offsetErr != nil || offset < 0 {
		return 0, invalid
	}
	if cursorHeight != height {
		return 0, v2api.NewFailure(http.StatusBadRequest, v2api.CodeInvalidArgument, "the participants changed since this cursor was issued; restart without a cursor")
	}
	return offset, nil
}

// serveBuilt answers with a value read at height by build, which no stored document backs.
func serveBuilt[V any](v *V2Handlers, ctx echo.Context, kind docs.DocKind, build func(context.Context, ChainClient, int64) (V, error)) error {
	height, err := v.committedHeight()
	if err != nil {
		return err
	}
	reqCtx := ctx.Request().Context()
	value, err := build(reqCtx, v.documents.chainAt(height), height)
	if err != nil {
		return v.readError(err)
	}
	epoch, err := v.documents.currentEpochAt(reqCtx, height)
	if err != nil {
		return v.readError(err)
	}
	return v2api.ServeValue(ctx, kind, v2api.Envelope{Height: height, Epoch: epoch, Data: value})
}

func (v *V2Handlers) getParticipant(ctx echo.Context) error {
	address := ctx.Param("address")
	return serveBuilt(v, ctx, kindParticipant, func(reqCtx context.Context, at ChainClient, _ int64) (gen.AccountDto, error) {
		return buildParticipant(reqCtx, at, address)
	})
}

func (v *V2Handlers) getExemptionUsage(ctx echo.Context) error {
	id, account := ctx.Param("id"), ctx.Param("account")
	return serveBuilt(v, ctx, kindExemptionUsage, func(reqCtx context.Context, at ChainClient, _ int64) (any, error) {
		return buildExemptionUsage(reqCtx, at, id, account)
	})
}

// blsSignatureData is the data of /v2/bls/signatures/{id}; a request the chain does not know has a null signing_request.
type blsSignatureData struct {
	SigningRequest        gen.RawProtoJson `json:"signing_request"`
	UncompressedSignature []byte           `json:"uncompressed_signature_128"`
}

func (v *V2Handlers) getBLSSignature(ctx echo.Context) error {
	requestID, err := hex.DecodeString(ctx.Param("id"))
	if err != nil {
		return v2api.NewFailure(http.StatusBadRequest, v2api.CodeInvalidArgument, "id must be hex encoded")
	}
	return serveBuilt(v, ctx, kindBLSSignature, func(reqCtx context.Context, at ChainClient, _ int64) (blsSignatureData, error) {
		signature, err := buildBLSSignature(reqCtx, at, requestID)
		if err != nil || !signature.found {
			return blsSignatureData{}, err
		}
		return blsSignatureData{SigningRequest: signature.request, UncompressedSignature: signature.uncompressed}, nil
	})
}
