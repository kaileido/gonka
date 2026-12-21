package queryapitest

import (
	"os"
	"path/filepath"
	"regexp"
	"runtime"
	"sort"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// canonicalPublicReadOnlyRoutes is the public Tier A set always published by the
// proxy (EDGE_API_ROUTE_PATHS_DEFAULT). Must match openapi.yaml minus optional
// verify/debug paths.
var canonicalPublicReadOnlyRoutes = []string{
	"/v1/status",
	"/v1/models",
	"/v1/governance/models",
	"/v1/governance/models-legacy",
	"/v1/pricing",
	"/v1/participants",
	"/v1/participants/{address}",
	"/v1/epochs/{epoch}",
	"/v1/epochs/{epoch}/participants",
	"/v1/poc-batches/{epoch}",
	"/v1/restrictions/status",
	"/v1/restrictions/exemptions",
	"/v1/restrictions/exemptions/{id}/usage/{account}",
	"/v1/bls/epoch/{id}",
	"/v1/bls/epochs/{id}",
	"/v1/bls/signatures/{request_id}",
	"/v1/bridge/addresses",
}

var edgeAPIOnlyRoutes = []string{
	"/v1/versions",
}

// canonicalOptionalReadOnlyRoutes are CPU-heavy verify/debug helpers served by
// edge-api but private on the proxy unless EDGE_API_EXPOSE_OPTIONAL_ROUTES=true.
var canonicalOptionalReadOnlyRoutes = []string{
	"/v1/verify-proof",
	"/v1/verify-block",
	"/v1/debug/pubkey-to-addr/{pubkey}",
	"/v1/debug/verify/{height}",
}

// canonicalReadOnlyRoutes is the full edge-api OpenAPI surface.
var canonicalReadOnlyRoutes = append(
	append(
		append([]string(nil), canonicalPublicReadOnlyRoutes...),
		edgeAPIOnlyRoutes...,
	),
	canonicalOptionalReadOnlyRoutes...,
)

const proxyEventsPath = "/v2/events"

// canonicalPublicV2Routes is the /v2 set the proxy publishes to edge-api besides proxyEventsPath (EDGE_API_V2_ROUTE_PATHS_DEFAULT).
var canonicalPublicV2Routes = []string{
	"/v2/status",
	"/v2/versions",
	"/v2/epochs/current",
	"/v2/epochs/{epoch}/participants",
	"/v2/participants",
	"/v2/models",
	"/v2/pricing",
	"/v2/governance/models",
	"/v2/restrictions",
	"/v2/restrictions/exemptions",
	"/v2/restrictions/exemptions/{id}/usage/{account}",
	"/v2/bridge/addresses",
	"/v2/bls/epochs/{id}",
	"/v2/bls/signatures/{id}",
}

// v2RoutesNotPublished are served by edge-api but not published: dapi owns the first path and the second stays private.
var v2RoutesNotPublished = []string{
	"/v2/participants/{address}",
	"/v2/poc/batches",
}

func TestReadOnlyRouteCount(t *testing.T) {
	assert.Len(t, canonicalPublicReadOnlyRoutes, 17)
	assert.Len(t, edgeAPIOnlyRoutes, 1)
	assert.Len(t, canonicalOptionalReadOnlyRoutes, 4)
	assert.Len(t, canonicalReadOnlyRoutes, 22)
}

func TestOpenAPIPathsMatchCanonicalReadOnlyRoutes(t *testing.T) {
	got := loadOpenAPIPaths(t)
	sort.Strings(got)
	want := append([]string(nil), canonicalReadOnlyRoutes...)
	sort.Strings(want)
	assert.Equal(t, want, got)
}

func TestProxyEntrypointPublicRoutesMatchCanonical(t *testing.T) {
	got := loadProxyEdgeAPIRoutePaths(t, "EDGE_API_ROUTE_PATHS_DEFAULT='")
	sort.Strings(got)
	want := append([]string(nil), canonicalPublicReadOnlyRoutes...)
	sort.Strings(want)
	assert.Equal(t, want, got)
	assert.NotContains(t, got, "/v1/versions")
}

func TestProxyEntrypointSkipsVersionsOverride(t *testing.T) {
	_, file, _, ok := runtime.Caller(0)
	require.True(t, ok)
	repoRoot := filepath.Clean(filepath.Join(filepath.Dir(file), "..", "..", ".."))
	path := filepath.Join(repoRoot, "proxy", "entrypoint.sh")
	b, err := os.ReadFile(path)
	require.NoError(t, err)
	require.Contains(t, string(b), `if [ "$route" = "/v1/versions" ]; then`)
}

func TestProxyEntrypointOptionalRoutesMatchCanonical(t *testing.T) {
	got := loadProxyEdgeAPIRoutePaths(t, "EDGE_API_OPTIONAL_ROUTE_PATHS_DEFAULT='")
	sort.Strings(got)
	want := append([]string(nil), canonicalOptionalReadOnlyRoutes...)
	sort.Strings(want)
	assert.Equal(t, want, got)
}

func TestProxyEntrypointOptionalRoutesPrivateByDefault(t *testing.T) {
	_, file, _, ok := runtime.Caller(0)
	require.True(t, ok)
	repoRoot := filepath.Clean(filepath.Join(filepath.Dir(file), "..", "..", ".."))
	path := filepath.Join(repoRoot, "proxy", "entrypoint.sh")
	b, err := os.ReadFile(path)
	require.NoError(t, err)
	script := string(b)
	require.Contains(t, script, `EDGE_API_EXPOSE_OPTIONAL_ROUTES=${EDGE_API_EXPOSE_OPTIONAL_ROUTES:-false}`)
	require.Contains(t, script, "optional_edge_api_blocked_prefixes")
	require.NotContains(t, extractQuotedSection(script, "EDGE_API_ROUTE_PATHS_DEFAULT='"), "/v1/verify-proof")
	require.Contains(t, extractQuotedSection(script, "EDGE_API_OPTIONAL_ROUTE_PATHS_DEFAULT='"), "/v1/verify-proof")
}

func loadOpenAPIPaths(t *testing.T) []string {
	t.Helper()
	_, file, _, ok := runtime.Caller(0)
	require.True(t, ok)
	path := filepath.Join(filepath.Dir(file), "..", "openapi.yaml")
	b, err := os.ReadFile(path)
	require.NoError(t, err)

	re := regexp.MustCompile(`(?m)^  (/v1/[^:]+):`)
	matches := re.FindAllStringSubmatch(string(b), -1)
	require.NotEmpty(t, matches)

	paths := make([]string, 0, len(matches))
	for _, m := range matches {
		paths = append(paths, m[1])
	}
	return paths
}

func loadProxyEdgeAPIRoutePaths(t *testing.T, startMarker string) []string {
	t.Helper()
	_, file, _, ok := runtime.Caller(0)
	require.True(t, ok)
	repoRoot := filepath.Clean(filepath.Join(filepath.Dir(file), "..", "..", ".."))
	path := filepath.Join(repoRoot, "proxy", "entrypoint.sh")
	b, err := os.ReadFile(path)
	require.NoError(t, err)

	re := regexp.MustCompile(`(?m)^(/v1/[^\s']+)`)
	section := extractQuotedSection(string(b), startMarker)
	matches := re.FindAllStringSubmatch(section, -1)
	require.NotEmpty(t, matches, "%s not found in proxy/entrypoint.sh", startMarker)

	paths := make([]string, 0, len(matches))
	for _, m := range matches {
		paths = append(paths, strings.TrimSpace(m[1]))
	}
	return paths
}

func extractQuotedSection(script, start string) string {
	const end = "'"
	i := strings.Index(script, start)
	if i < 0 {
		return ""
	}
	rest := script[i+len(start):]
	j := strings.Index(rest, end)
	if j < 0 {
		return ""
	}
	return rest[:j]
}

// Test flow:
//  1. Read the /v2 route list EDGE_API_V2_ROUTE_PATHS_DEFAULT from proxy/entrypoint.sh.
//  2. Expect it to equal canonicalPublicV2Routes and not to list the event stream, which has a location of its own.
func TestProxyEntrypointV2RoutesMatchCanonical(t *testing.T) {
	got := loadProxyV2RoutePaths(t, "EDGE_API_V2_ROUTE_PATHS_DEFAULT='")
	sort.Strings(got)
	want := append([]string(nil), canonicalPublicV2Routes...)
	sort.Strings(want)
	assert.Equal(t, want, got)
	assert.NotContains(t, got, proxyEventsPath)
}

// Test flow:
//  1. Read the paths of openapi.v2.yaml.
//  2. Expect the published routes, the event stream and the two unpublished routes, so a new /v2 route fails here until it is placed.
func TestOpenAPIV2PathsAreThePublishedRoutesEventsAndTheUnpublished(t *testing.T) {
	_, file, _, ok := runtime.Caller(0)
	require.True(t, ok)
	contents, err := os.ReadFile(filepath.Join(filepath.Dir(file), "..", "openapi.v2.yaml"))
	require.NoError(t, err)
	var got []string
	for _, match := range regexp.MustCompile(`(?m)^  (/v2/[^:]+):`).FindAllStringSubmatch(string(contents), -1) {
		got = append(got, match[1])
	}
	want := append(append(append([]string(nil), canonicalPublicV2Routes...), proxyEventsPath), v2RoutesNotPublished...)
	sort.Strings(got)
	sort.Strings(want)
	assert.Equal(t, want, got)
}

// Test flow:
//  1. Cut the /v2/events location out of proxy/entrypoint.sh.
//  2. Expect it to proxy to edge-api over HTTP/1.1 with buffering and gzip off and the long transfer timeout as read timeout.
func TestProxyEntrypointEventsLocationIsUnbufferedAndLongLived(t *testing.T) {
	_, file, _, ok := runtime.Caller(0)
	require.True(t, ok)
	contents, err := os.ReadFile(filepath.Join(filepath.Dir(file), "..", "..", "..", "proxy", "entrypoint.sh"))
	require.NoError(t, err)
	script := string(contents)
	start := strings.Index(script, "location = "+proxyEventsPath+" {")
	require.GreaterOrEqual(t, start, 0, "events location not found in proxy/entrypoint.sh")
	length := strings.Index(script[start:], "\n        }\n")
	require.Positive(t, length, "events location is not closed")
	block := script[start : start+length]
	for _, directive := range []string{
		"proxy_pass http://edge_api_backend;",
		"proxy_http_version 1.1;",
		"proxy_buffering off;",
		"gzip off;",
		"${LIMIT_CONN_RULE_EDGE_API_EVENTS}",
		"proxy_read_timeout ${GONKA_API_TRANSFER_TIMEOUT}s;",
	} {
		assert.Contains(t, block, directive)
	}
}

func loadProxyV2RoutePaths(t *testing.T, startMarker string) []string {
	t.Helper()
	_, file, _, ok := runtime.Caller(0)
	require.True(t, ok)
	contents, err := os.ReadFile(filepath.Join(filepath.Dir(file), "..", "..", "..", "proxy", "entrypoint.sh"))
	require.NoError(t, err)
	section := extractQuotedSection(string(contents), startMarker)
	matches := regexp.MustCompile(`(?m)^(/v2/[^\s']+)`).FindAllStringSubmatch(section, -1)
	require.NotEmpty(t, matches, "%s not found in proxy/entrypoint.sh", startMarker)
	paths := make([]string, 0, len(matches))
	for _, match := range matches {
		paths = append(paths, strings.TrimSpace(match[1]))
	}
	return paths
}
