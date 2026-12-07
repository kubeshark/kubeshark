package kubernetes

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

// The proxy in front of the local Hub answers with the operator's kubeconfig
// credentials, so a page on any origin must not be able to read those answers.
// Only the Hub's own origin, reached through the proxy, may be allowed.
func TestRerouteSelfAPIRejectsForeignOrigin(t *testing.T) {
	upstreamCalled := false
	upstream := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		upstreamCalled = true
		w.WriteHeader(http.StatusOK)
	})

	handler := getRerouteHttpHandlerSelfAPI(upstream, "ns", "svc")

	req := httptest.NewRequest(http.MethodGet, "http://127.0.0.1:8899/api/mcp", nil)
	req.Header.Set("Origin", "http://evil.example")
	rec := httptest.NewRecorder()

	handler.ServeHTTP(rec, req)

	if got := rec.Header().Get("Access-Control-Allow-Origin"); got != "" {
		t.Fatalf("a foreign origin was allowed to read the response: Access-Control-Allow-Origin = %q", got)
	}
	if strings.Contains(strings.ToLower(rec.Header().Get("Access-Control-Allow-Credentials")), "true") {
		t.Fatalf("credentials were allowed for a foreign origin: %q",
			rec.Header().Get("Access-Control-Allow-Credentials"))
	}
	if rec.Code != http.StatusForbidden {
		t.Fatalf("expected the foreign origin to be refused with 403, got %d", rec.Code)
	}
	if upstreamCalled {
		t.Fatalf("the request was still forwarded upstream with the operator credentials")
	}
}

// A same-origin request from the Hub's own front end, which is served through
// the same proxy port, must keep working.
func TestRerouteSelfAPIAllowsProxyOrigin(t *testing.T) {
	upstream := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusOK)
	})

	handler := getRerouteHttpHandlerSelfAPI(upstream, "ns", "svc")

	req := httptest.NewRequest(http.MethodGet, "http://127.0.0.1:8899/api/mcp", nil)
	req.Header.Set("Origin", "http://127.0.0.1:8899")
	rec := httptest.NewRecorder()

	handler.ServeHTTP(rec, req)

	if rec.Code != http.StatusOK {
		t.Fatalf("expected the Hub's own origin to work, got %d", rec.Code)
	}
	if got := rec.Header().Get("Access-Control-Allow-Origin"); got != "http://127.0.0.1:8899" {
		t.Fatalf("expected the request origin to be echoed, got %q", got)
	}
	if got := rec.Header().Get("Access-Control-Allow-Credentials"); got != "true" {
		t.Fatalf("expected credentials to stay allowed for the Hub's own origin, got %q", got)
	}
}
