package docs

import (
	"net/http"
	"strconv"
	"strings"

	"github.com/labstack/echo/v4"

	"common/queryapi/v1compat"
)

const (
	// HeaderBlockHeight carries the height the served document was built at.
	HeaderBlockHeight = "X-Block-Height"
	headerETag        = "ETag"
	headerIfNoneMatch = "If-None-Match"
	// matchAnyETag is the If-None-Match value that matches any stored representation.
	matchAnyETag   = "*"
	weakETagPrefix = "W/"
	encodingGzip   = "gzip"
)

// Serve answers one request with a stored document: 304 for a matching If-None-Match, the gzip bytes when the client accepts them, the stored bytes otherwise.
// The ETag is weak because the gzip, plain and indented bodies of one document are different bytes behind one validator.
// ?pretty and a server in debug mode re-indent the stored bytes, so the body equals what v1compat.Write writes for the same value.
func Serve(ctx echo.Context, doc *Doc) error {
	header := ctx.Response().Header()
	header.Set(headerETag, weakETagPrefix+doc.ETag)
	header.Set(HeaderBlockHeight, strconv.FormatInt(doc.Height, 10))
	header.Add(echo.HeaderVary, echo.HeaderAcceptEncoding)

	if MatchesETag(ctx.Request().Header.Get(headerIfNoneMatch), doc.ETag) {
		return ctx.NoContent(http.StatusNotModified)
	}
	if v1compat.Indented(ctx) {
		return v1compat.WriteEncoded(ctx, http.StatusOK, doc.V1)
	}
	if AcceptsGzip(ctx.Request().Header.Get(echo.HeaderAcceptEncoding)) {
		header.Set(echo.HeaderContentEncoding, encodingGzip)
		return ctx.Blob(http.StatusOK, echo.MIMEApplicationJSON, doc.V1Gzip)
	}
	return ctx.Blob(http.StatusOK, echo.MIMEApplicationJSON, doc.V1)
}

// MatchesETag reports whether an If-None-Match value lists etag or the wildcard, comparing weakly as RFC 9110 requires for this header.
func MatchesETag(ifNoneMatch, etag string) bool {
	etag = strings.TrimPrefix(etag, weakETagPrefix)
	for _, candidate := range strings.Split(ifNoneMatch, ",") {
		candidate = strings.TrimPrefix(strings.TrimSpace(candidate), weakETagPrefix)
		if candidate == matchAnyETag || candidate == etag {
			return true
		}
	}
	return false
}

// AcceptsGzip reports whether an Accept-Encoding value lists gzip with a quality above zero.
func AcceptsGzip(acceptEncoding string) bool {
	for _, item := range strings.Split(acceptEncoding, ",") {
		name, params, _ := strings.Cut(strings.TrimSpace(item), ";")
		if !strings.EqualFold(strings.TrimSpace(name), encodingGzip) {
			continue
		}
		quality, hasQuality := strings.CutPrefix(strings.ReplaceAll(strings.TrimSpace(params), " ", ""), "q=")
		if !hasQuality {
			return true
		}
		value, err := strconv.ParseFloat(quality, 64)
		return err == nil && value > 0
	}
	return false
}
