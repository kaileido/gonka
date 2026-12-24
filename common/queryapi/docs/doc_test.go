package docs_test

import (
	"bytes"
	"compress/gzip"
	"io"
	"net/http"
	"net/http/httptest"
	"regexp"
	"strconv"
	"testing"
	"time"

	"github.com/labstack/echo/v4"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"common/queryapi/docs"
)

type sampleBody struct {
	Name  string `json:"name"`
	Count int64  `json:"count"`
	Note  string `json:"note"`
}

var sampleKey = docs.DocKey{Kind: docs.KindEpochLatest}

func newSampleDoc(t *testing.T, height int64, body sampleBody) *docs.Doc {
	t.Helper()
	doc, err := docs.NewDoc(sampleKey, height, 7, docs.Block, true, body, time.Time{})
	require.NoError(t, err)
	return doc
}

// serveDoc answers one request through Echo with the document's Serve handler.
func serveDoc(t *testing.T, doc *docs.Doc, target string, headers map[string]string) *httptest.ResponseRecorder {
	t.Helper()
	router := echo.New()
	router.GET("/doc", func(c echo.Context) error { return docs.Serve(c, doc) })
	request := httptest.NewRequest(http.MethodGet, target, nil)
	for name, value := range headers {
		request.Header.Set(name, value)
	}
	recorder := httptest.NewRecorder()
	router.ServeHTTP(recorder, request)
	return recorder
}

// Test flow:
//  1. Encode one value with NewDoc and with Echo's own JSON response.
//  2. Expect the same bytes, including the trailing newline and the escaping of markup characters.
//  3. Expect the gzip form to decompress to those bytes.
func TestNewDoc_EncodesLikeEchoAndKeepsAMatchingGzip(t *testing.T) {
	body := sampleBody{Name: "a<b>&c", Count: 1 << 40, Note: "n"}
	router := echo.New()
	router.GET("/json", func(c echo.Context) error { return c.JSON(http.StatusOK, body) })
	recorder := httptest.NewRecorder()
	router.ServeHTTP(recorder, httptest.NewRequest(http.MethodGet, "/json", nil))

	doc := newSampleDoc(t, 5, body)

	assert.Equal(t, recorder.Body.Bytes(), doc.V1)
	reader, err := gzip.NewReader(bytes.NewReader(doc.V1Gzip))
	require.NoError(t, err)
	decompressed, err := io.ReadAll(reader)
	require.NoError(t, err)
	assert.Equal(t, doc.V1, decompressed)
}

// Test flow:
//  1. Build documents at two heights, once with equal bodies and once with a changed body.
//  2. Expect the ETag to follow the bytes alone: equal across heights, different when the body differs.
//  3. Expect the form `"<kind>:<16 hex>"`.
func TestNewDoc_ETagFollowsTheBytesNotTheHeight(t *testing.T) {
	body := sampleBody{Name: "x", Count: 1}

	atFirst := newSampleDoc(t, 10, body)
	atSecond := newSampleDoc(t, 11, body)
	changed := newSampleDoc(t, 11, sampleBody{Name: "x", Count: 2})

	assert.Equal(t, atFirst.ETag, atSecond.ETag)
	assert.NotEqual(t, atFirst.ETag, changed.ETag)
	assert.Regexp(t, regexp.MustCompile(`^"epoch\.latest:[0-9a-f]{16}"$`), atFirst.ETag)
}

// Test flow:
//  1. Serve one document with no conditional or encoding headers.
//  2. Expect 200, the stored bytes, the ETag and the height of the document in X-Block-Height.
func TestServe_SendsTheStoredBytesWithETagAndHeight(t *testing.T) {
	doc := newSampleDoc(t, 42, sampleBody{Name: "x"})

	recorder := serveDoc(t, doc, "/doc", nil)

	assert.Equal(t, http.StatusOK, recorder.Code)
	assert.Equal(t, doc.V1, recorder.Body.Bytes())
	assert.Equal(t, "W/"+doc.ETag, recorder.Header().Get("ETag"))
	assert.Equal(t, strconv.FormatInt(doc.Height, 10), recorder.Header().Get(docs.HeaderBlockHeight))
	assert.Equal(t, echo.MIMEApplicationJSON, recorder.Header().Get(echo.HeaderContentType))
	assert.Empty(t, recorder.Header().Get(echo.HeaderContentEncoding))
}

// Test flow:
//  1. Send If-None-Match with the document's ETag, in a list, as a weak tag and as the wildcard, and with another tag.
//  2. Expect 304 with no body for the first three, and the full body for the other tag.
func TestServe_AnswersNotModifiedForAMatchingETag(t *testing.T) {
	doc := newSampleDoc(t, 1, sampleBody{Name: "x"})
	matching := map[string]string{
		"exact":    doc.ETag,
		"in list":  `"other", ` + doc.ETag,
		"weak":     "W/" + doc.ETag,
		"wildcard": "*",
	}

	for name, value := range matching {
		recorder := serveDoc(t, doc, "/doc", map[string]string{"If-None-Match": value})
		assert.Equal(t, http.StatusNotModified, recorder.Code, name)
		assert.Empty(t, recorder.Body.Bytes(), name)
		assert.Equal(t, "W/"+doc.ETag, recorder.Header().Get("ETag"), name)
	}

	other := serveDoc(t, doc, "/doc", map[string]string{"If-None-Match": `"other"`})
	assert.Equal(t, http.StatusOK, other.Code)
	assert.Equal(t, doc.V1, other.Body.Bytes())
}

// Test flow:
//  1. Fetch one document gzip-encoded and plain.
//  2. Expect the same weak ETag on both, since the two bodies are different bytes of one representation.
func TestServe_SendsAWeakETagForGzipAndPlainBodies(t *testing.T) {
	doc := newSampleDoc(t, 1, sampleBody{Name: "x"})

	gzipped := serveDoc(t, doc, "/doc", map[string]string{"Accept-Encoding": "gzip"})
	plain := serveDoc(t, doc, "/doc", nil)

	assert.Equal(t, "gzip", gzipped.Header().Get(echo.HeaderContentEncoding))
	assert.Empty(t, plain.Header().Get(echo.HeaderContentEncoding))
	assert.Equal(t, "W/"+doc.ETag, gzipped.Header().Get("ETag"))
	assert.Equal(t, gzipped.Header().Get("ETag"), plain.Header().Get("ETag"))
}

// Test flow:
//  1. Send If-None-Match as the weak tag the server sends and as the bare tag, for a gzip and a plain request.
//  2. Expect 304 with no body for all four.
func TestServe_AnswersNotModifiedForTheWeakAndBareTagOnBothEncodings(t *testing.T) {
	doc := newSampleDoc(t, 1, sampleBody{Name: "x"})
	encodings := map[string]string{"gzip": "gzip", "plain": ""}
	validators := map[string]string{"weak": "W/" + doc.ETag, "bare": doc.ETag}

	for encodingName, acceptEncoding := range encodings {
		for validatorName, validator := range validators {
			headers := map[string]string{"If-None-Match": validator}
			if acceptEncoding != "" {
				headers["Accept-Encoding"] = acceptEncoding
			}
			recorder := serveDoc(t, doc, "/doc", headers)
			assert.Equal(t, http.StatusNotModified, recorder.Code, encodingName+" "+validatorName)
			assert.Empty(t, recorder.Body.Bytes(), encodingName+" "+validatorName)
		}
	}
}

// Test flow:
//  1. Ask with gzip accepted, accepted with quality zero, and not mentioned.
//  2. Expect the stored gzip bytes with Content-Encoding only for the first, and Vary on every answer.
func TestServe_SendsGzipOnlyWhenAccepted(t *testing.T) {
	doc := newSampleDoc(t, 1, sampleBody{Name: "x"})

	accepted := serveDoc(t, doc, "/doc", map[string]string{"Accept-Encoding": "br, gzip;q=0.8"})
	refused := serveDoc(t, doc, "/doc", map[string]string{"Accept-Encoding": "gzip;q=0"})
	absent := serveDoc(t, doc, "/doc", nil)

	assert.Equal(t, "gzip", accepted.Header().Get(echo.HeaderContentEncoding))
	assert.Equal(t, doc.V1Gzip, accepted.Body.Bytes())
	assert.Empty(t, refused.Header().Get(echo.HeaderContentEncoding))
	assert.Equal(t, doc.V1, refused.Body.Bytes())
	assert.Equal(t, doc.V1, absent.Body.Bytes())
	for _, recorder := range []*httptest.ResponseRecorder{accepted, refused, absent} {
		assert.Contains(t, recorder.Header().Values(echo.HeaderVary), echo.HeaderAcceptEncoding)
	}
}

// Test flow:
//  1. Ask for ?pretty on the stored document and on Echo's JSON response for the same value.
//  2. Expect identical bytes.
func TestServe_PrettyEqualsEchosIndentedJSON(t *testing.T) {
	body := sampleBody{Name: "x", Count: 3, Note: "<n>"}
	router := echo.New()
	router.GET("/json", func(c echo.Context) error { return c.JSON(http.StatusOK, body) })
	recorder := httptest.NewRecorder()
	router.ServeHTTP(recorder, httptest.NewRequest(http.MethodGet, "/json?pretty", nil))

	served := serveDoc(t, newSampleDoc(t, 1, body), "/doc?pretty", nil)

	assert.Equal(t, recorder.Body.String(), served.Body.String())
}

// Test flow:
//  1. Serve the stored document from an Echo server in debug mode, and answer the same value with Echo's JSON response from another.
//  2. Expect identical indented bytes without ?pretty.
func TestServe_DebugModeIndentsLikeEchosJSON(t *testing.T) {
	body := sampleBody{Name: "x", Count: 3, Note: "<n>"}
	reference := echo.New()
	reference.Debug = true
	reference.GET("/json", func(c echo.Context) error { return c.JSON(http.StatusOK, body) })
	want := httptest.NewRecorder()
	reference.ServeHTTP(want, httptest.NewRequest(http.MethodGet, "/json", nil))

	debugging := echo.New()
	debugging.Debug = true
	doc := newSampleDoc(t, 1, body)
	debugging.GET("/doc", func(c echo.Context) error { return docs.Serve(c, doc) })
	got := httptest.NewRecorder()
	debugging.ServeHTTP(got, httptest.NewRequest(http.MethodGet, "/doc", nil))

	assert.Equal(t, want.Body.String(), got.Body.String())
}
