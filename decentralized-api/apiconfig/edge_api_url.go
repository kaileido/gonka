package apiconfig

import (
	"fmt"
	"net/url"
)

const (
	urlSchemeHTTP  = "http"
	urlSchemeHTTPS = "https"
)

// ValidateEdgeApiUrl accepts an empty value, which turns the proxy off, or an http or https base URL with a host and no path, query or fragment.
func ValidateEdgeApiUrl(raw string) error {
	if raw == "" {
		return nil
	}
	parsed, err := url.Parse(raw)
	if err != nil {
		return fmt.Errorf("api.edge_api_url %q: %w", raw, err)
	}
	hasPath := parsed.Path != "" && parsed.Path != "/"
	if (parsed.Scheme != urlSchemeHTTP && parsed.Scheme != urlSchemeHTTPS) || parsed.Hostname() == "" || hasPath || parsed.RawQuery != "" || parsed.Fragment != "" {
		return fmt.Errorf("api.edge_api_url %q must be an http or https base URL with a host and no path, query or fragment", raw)
	}
	return nil
}
