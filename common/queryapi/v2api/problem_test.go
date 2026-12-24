package v2api

import (
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/labstack/echo/v4"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

const secretCause = "dial tcp 10.0.0.7:9090: connection refused"

func serveError(t *testing.T, path string, err error) (*httptest.ResponseRecorder, bool) {
	t.Helper()
	router := echo.New()
	fellBack := false
	router.HTTPErrorHandler = ErrorHandler(func(error, echo.Context) { fellBack = true })
	router.GET("/*", func(echo.Context) error { return err })
	recorder := httptest.NewRecorder()
	router.ServeHTTP(recorder, httptest.NewRequest(http.MethodGet, path, nil))
	return recorder, fellBack
}

// Test flow:
//  1. Return each kind of error from a /v2 handler: an HTTP error of each class carrying an internal address, a handler failure and a plain error.
//  2. Decode the answer.
//  3. Expect problem+json with the status and code the error maps to, a fixed detail for every error but a handler failure, the internal address nowhere, and Retry-After on a busy answer only.
func TestErrorHandlerMapsErrorsToProblems(t *testing.T) {
	cases := []struct {
		name       string
		err        error
		wantStatus int
		wantCode   string
		wantDetail string
	}{
		{"bad request", echo.NewHTTPError(http.StatusBadRequest, secretCause), http.StatusBadRequest, CodeInvalidArgument, detailInvalid},
		{"not found", echo.NewHTTPError(http.StatusNotFound, secretCause), http.StatusNotFound, CodeNotFound, detailNotFound},
		{"too large", echo.NewHTTPError(http.StatusRequestEntityTooLarge, secretCause), http.StatusRequestEntityTooLarge, CodeTooLarge, detailTooLarge},
		{"node is rate limiting", echo.NewHTTPError(http.StatusTooManyRequests, secretCause), http.StatusServiceUnavailable, CodeBusy, detailBusy},
		{"node refuses us", echo.NewHTTPError(http.StatusForbidden, secretCause), http.StatusServiceUnavailable, CodeUpstreamUnavailable, upstreamDetail},
		{"node error with a cause", echo.NewHTTPError(http.StatusInternalServerError, secretCause), http.StatusServiceUnavailable, CodeUpstreamUnavailable, upstreamDetail},
		{"plain error", errors.New(secretCause), http.StatusServiceUnavailable, CodeUpstreamUnavailable, upstreamDetail},
		{"handler failure", NewFailure(http.StatusServiceUnavailable, CodeNotReady, "no committed height"), http.StatusServiceUnavailable, CodeNotReady, "no committed height"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			recorder, fellBack := serveError(t, "/v2/anything", c.err)

			require.False(t, fellBack)
			assert.Equal(t, MIMEProblem, recorder.Header().Get(echo.HeaderContentType))
			var problem Problem
			require.NoError(t, json.Unmarshal(recorder.Body.Bytes(), &problem))
			assert.Equal(t, c.wantStatus, recorder.Code)
			assert.Equal(t, c.wantStatus, problem.Status)
			assert.Equal(t, ProblemType, problem.Type)
			assert.Equal(t, c.wantCode, problem.Code)
			assert.Equal(t, http.StatusText(c.wantStatus), problem.Title)
			assert.Equal(t, c.wantDetail, problem.Detail)
			assert.NotContains(t, recorder.Body.String(), "10.0.0.7")
			assert.Equal(t, c.wantCode == CodeBusy, recorder.Header().Get(echo.HeaderRetryAfter) == retryAfterSeconds)
		})
	}
}

// Test flow:
//  1. Return a handler failure and an HTTP error from a /v2 handler.
//  2. Decode each answer into a plain map.
//  3. Expect type about:blank, the code of the error in the code member and the HTTP status phrase as the title.
func TestErrorHandlerAnswersAboutBlankWithACodeMember(t *testing.T) {
	cases := []struct {
		name     string
		err      error
		wantCode string
	}{
		{"handler failure", NewFailure(http.StatusServiceUnavailable, CodeNotReady, "no committed height"), "not_ready"},
		{"http error", echo.NewHTTPError(http.StatusBadRequest, "bad"), "invalid_argument"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			recorder, _ := serveError(t, "/v2/x", c.err)

			var body map[string]any
			require.NoError(t, json.Unmarshal(recorder.Body.Bytes(), &body))
			assert.Equal(t, "about:blank", body["type"])
			assert.Equal(t, c.wantCode, body["code"])
			assert.Equal(t, http.StatusText(recorder.Code), body["title"])
		})
	}
}

// Test flow:
//  1. Return an error from a /v1 handler.
//  2. Serve the request through the error handler.
//  3. Expect the fallback to answer, so /v1 error bodies stay what they were.
func TestErrorHandlerLeavesOtherPathsToTheFallback(t *testing.T) {
	_, fellBack := serveError(t, "/v1/anything", echo.NewHTTPError(http.StatusBadRequest, "bad"))

	assert.True(t, fellBack)
}

// Test flow:
//  1. Build the ETag of two answers that differ only in the epoch, and of two that differ in nothing.
//  2. Compare them.
//  3. Expect equal parts to give equal weak ETags and a different part a different one.
func TestETagFollowsTheDataAndTheEpochOnly(t *testing.T) {
	first := ETag("models.active", "body", "7")

	assert.Equal(t, first, ETag("models.active", "body", "7"))
	assert.NotEqual(t, first, ETag("models.active", "body", "8"))
	assert.Contains(t, first, `W/"models.active:v2:`)
}
