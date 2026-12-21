// Package v2api is the one place that turns a value into a /v2 response: the envelope, its headers and the problem+json errors.
// See common/queryapi/docs/README.md.
package v2api

import (
	"errors"
	"log/slog"
	"net/http"
	"strings"

	"github.com/labstack/echo/v4"

	"common/queryapi/v1compat"
)

// PathPrefix is what every /v2 path starts with.
const PathPrefix = "/v2/"

// EventsPath is the one /v2 route that is a stream.
const EventsPath = PathPrefix + "events"

// MIMEProblem is the content type of an error answer, RFC 9457.
const MIMEProblem = "application/problem+json"

// ProblemType is the type of every problem, RFC 9457 section 4.2.1; the code member says what went wrong.
const ProblemType = "about:blank"

// The codes of a problem, its code member.
const (
	CodeNotFound            = "not_found"
	CodeInvalidArgument     = "invalid_argument"
	CodeNotReady            = "not_ready"
	CodeUpstreamUnavailable = "upstream_unavailable"
	CodeBusy                = "busy"
	CodeTooLarge            = "too_large"
)

// upstreamDetail is what a client is told about a failed node read; the cause is logged only.
const upstreamDetail = "the chain node could not answer"

// retryAfterSeconds is the Retry-After of every busy answer.
const retryAfterSeconds = "1"

// The details of a problem that comes from an error without a Failure; handlers that know what is wrong return a Failure with a detail of their own.
const (
	detailInvalid  = "the request is not valid"
	detailNotFound = "nothing answers to this request"
	detailMethod   = "method not allowed"
	detailTooLarge = "the request is too large"
	detailBusy     = "the chain node is busy"
)

// Problem is the body of an error answer.
type Problem struct {
	Type   string `json:"type"`
	Title  string `json:"title"`
	Status int    `json:"status"`
	Code   string `json:"code"`
	Detail string `json:"detail,omitempty"`
	Height int64  `json:"height,omitempty"`
}

// Failure is an error a /v2 handler returns on purpose.
type Failure struct {
	Status int
	Code   string
	Detail string
	Height int64
}

// Error returns the code and the detail.
func (f *Failure) Error() string { return f.Code + ": " + f.Detail }

// NewFailure returns a Failure with status, code and detail.
func NewFailure(status int, code, detail string) *Failure {
	return &Failure{Status: status, Code: code, Detail: detail}
}

// ErrorHandler answers errors on /v2 paths as problem+json and passes every other path to fallback.
// Only a Failure carries a detail a handler wrote; any other error gets a fixed one, and the cause of a node failure is logged, never sent.
func ErrorHandler(fallback echo.HTTPErrorHandler) echo.HTTPErrorHandler {
	return func(err error, ctx echo.Context) {
		if !strings.HasPrefix(ctx.Request().URL.Path, PathPrefix) || ctx.Response().Committed {
			fallback(err, ctx)
			return
		}
		problem := problemOf(err)
		if problem.Code == CodeUpstreamUnavailable {
			slog.Error("v2 request failed", "path", ctx.Request().URL.Path, "error", err)
		}
		_ = writeProblem(ctx, problem)
	}
}

func problemOf(err error) *Failure {
	var failure *Failure
	if errors.As(err, &failure) {
		return failure
	}
	var httpError *echo.HTTPError
	if !errors.As(err, &httpError) {
		return NewFailure(http.StatusServiceUnavailable, CodeUpstreamUnavailable, upstreamDetail)
	}
	switch httpError.Code {
	case http.StatusBadRequest:
		return NewFailure(http.StatusBadRequest, CodeInvalidArgument, detailInvalid)
	case http.StatusNotFound:
		return NewFailure(http.StatusNotFound, CodeNotFound, detailNotFound)
	case http.StatusMethodNotAllowed:
		return NewFailure(http.StatusMethodNotAllowed, CodeInvalidArgument, detailMethod)
	case http.StatusRequestEntityTooLarge:
		return NewFailure(http.StatusRequestEntityTooLarge, CodeTooLarge, detailTooLarge)
	case http.StatusTooManyRequests:
		return NewFailure(http.StatusServiceUnavailable, CodeBusy, detailBusy)
	}
	return NewFailure(http.StatusServiceUnavailable, CodeUpstreamUnavailable, upstreamDetail)
}

func writeProblem(ctx echo.Context, failure *Failure) error {
	body, err := v1compat.Encode(Problem{
		Type:   ProblemType,
		Title:  http.StatusText(failure.Status),
		Status: failure.Status,
		Code:   failure.Code,
		Detail: failure.Detail,
		Height: failure.Height,
	})
	if err != nil {
		return err
	}
	if failure.Code == CodeBusy {
		ctx.Response().Header().Set(echo.HeaderRetryAfter, retryAfterSeconds)
	}
	return ctx.Blob(failure.Status, MIMEProblem, body)
}
