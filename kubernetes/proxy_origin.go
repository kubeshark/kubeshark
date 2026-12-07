package kubernetes

import (
	"fmt"
	"net/http"
	"net/url"
	"strings"

	"github.com/kubeshark/kubeshark/config"
)

// proxyOrigin returns the only origin the local proxy is willing to answer
// with credentials: the Hub front end served by the same proxy.
func proxyOrigin() string {
	return fmt.Sprintf("http://%s:%d", config.Config.Tap.Proxy.Host, config.Config.Tap.Proxy.Front.Port)
}

// allowedCORSOrigin returns the value to echo in Access-Control-Allow-Origin,
// or "" when the request must not receive cross-origin access.
//
// The proxy answers with the operator's kubeconfig credentials, so a page on
// any other origin must not be able to read those answers. Requests without
// an Origin header (curl, the CLI, the Hub's own non-browser calls) are not
// cross-origin and keep working.
func allowedCORSOrigin(r *http.Request) string {
	origin := r.Header.Get("Origin")
	if origin == "" {
		return ""
	}
	if strings.EqualFold(origin, proxyOrigin()) {
		// Echo the origin rather than "*": the two are not combinable with
		// Access-Control-Allow-Credentials: true.
		return origin
	}
	// Also accept the request's own origin, which is what a same-origin
	// request from the proxied front end sends when the host is reached by
	// another name (for example a port-forward on a different address).
	if u, err := url.Parse(origin); err == nil && strings.EqualFold(u.Host, r.Host) {
		return origin
	}
	return ""
}
