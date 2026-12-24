package v2api

import (
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"net/http"
	"strconv"

	"github.com/labstack/echo/v4"

	"common/queryapi/docs"
	"common/queryapi/v1compat"
)

// HeaderEpoch carries the epoch the answer belongs to.
const HeaderEpoch = "X-Epoch"

const cacheControlRevalidate = "max-age=0, must-revalidate"

const cacheControlImmutable = "public, max-age=31536000, immutable"

const headerETag = "ETag"

const headerIfNoneMatch = "If-None-Match"

const headerCacheControl = "Cache-Control"

const encodingGzip = "gzip"

// Envelope wraps every successful /v2 answer: the height its data was read at and the epoch it belongs to.
type Envelope struct {
	Height int64  `json:"height"`
	Epoch  uint64 `json:"epoch"`
	Data   any    `json:"data"`
}

// Encode is the one encoder of /v2 bodies.
func Encode(envelope Envelope) ([]byte, error) { return v1compat.Encode(envelope) }

// Meta is what a /v2 answer says about its body besides the bytes.
type Meta struct {
	Height    int64
	Epoch     uint64
	ETag      string
	Immutable bool
}

// Serve answers with an encoded body: 304 for a matching If-None-Match, the gzip form when the client accepts it.
// The ETag names the data and the epoch, not the height, so a 304 still reports the new height in X-Block-Height.
func Serve(ctx echo.Context, meta Meta, body *docs.EncodedBody) error {
	header := ctx.Response().Header()
	header.Set(headerETag, meta.ETag)
	header.Set(docs.HeaderBlockHeight, strconv.FormatInt(meta.Height, 10))
	header.Set(HeaderEpoch, strconv.FormatUint(meta.Epoch, 10))
	header.Add(echo.HeaderVary, echo.HeaderAcceptEncoding)
	header.Set(headerCacheControl, cacheControlRevalidate)
	if meta.Immutable {
		header.Set(headerCacheControl, cacheControlImmutable)
	}
	if docs.MatchesETag(ctx.Request().Header.Get(headerIfNoneMatch), meta.ETag) {
		return ctx.NoContent(http.StatusNotModified)
	}
	if v1compat.Indented(ctx) {
		return v1compat.WriteEncoded(ctx, http.StatusOK, body.JSON)
	}
	if docs.AcceptsGzip(ctx.Request().Header.Get(echo.HeaderAcceptEncoding)) {
		header.Set(echo.HeaderContentEncoding, encodingGzip)
		return ctx.Blob(http.StatusOK, echo.MIMEApplicationJSON, body.Gzip)
	}
	return ctx.Blob(http.StatusOK, echo.MIMEApplicationJSON, body.JSON)
}

// etagHashHexLength is how many hex characters of the hash the ETag keeps.
const etagHashHexLength = 16

// ETag is the weak validator of an answer, from the document kind and the parts that decide its content; the height is not one of them.
func ETag(kind docs.DocKind, parts ...string) string {
	hash := sha256.New()
	for _, part := range parts {
		hash.Write([]byte(part))
		hash.Write([]byte{0})
	}
	return fmt.Sprintf(`W/"%s:v2:%s"`, kind, hex.EncodeToString(hash.Sum(nil))[:etagHashHexLength])
}

// ServeValue answers with an envelope that no document holds: the ETag comes from the data and the epoch.
func ServeValue(ctx echo.Context, kind docs.DocKind, envelope Envelope) error {
	data, err := v1compat.Encode(envelope.Data)
	if err != nil {
		return err
	}
	body, err := Encode(envelope)
	if err != nil {
		return err
	}
	compressed, err := docs.Compress(body)
	if err != nil {
		return err
	}
	meta := Meta{Height: envelope.Height, Epoch: envelope.Epoch, ETag: ETag(kind, string(data), strconv.FormatUint(envelope.Epoch, 10))}
	return Serve(ctx, meta, &docs.EncodedBody{JSON: body, Gzip: compressed})
}
