package kubernetes

import (
	"net/http"
	"net/http/httptest"
	"testing"
)

func TestRerouteSelfAPIRejectsForeignOrigin(t *testing.T) {
	upstreamCalled := false
	upstream := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		upstreamCalled = true
		w.WriteHeader(http.StatusOK)
	})

	req := httptest.NewRequest(http.MethodGet, "http://127.0.0.1:8899/api/mcp", nil)
	req.Header.Set("Origin", "http://evil.example")
	rec := httptest.NewRecorder()

	getRerouteHttpHandlerSelfAPI(upstream, "ns", "svc").ServeHTTP(rec, req)

	if rec.Code != http.StatusForbidden {
		t.Fatalf("expected the foreign origin to be refused with 403, got %d", rec.Code)
	}
	if got := rec.Header().Get("Access-Control-Allow-Origin"); got != "" {
		t.Fatalf("a foreign origin was allowed to read the response: Access-Control-Allow-Origin = %q", got)
	}
	if got := rec.Header().Get("Access-Control-Allow-Credentials"); got != "" {
		t.Fatalf("credentials were allowed for a foreign origin: %q", got)
	}
	if upstreamCalled {
		t.Fatalf("the request was forwarded upstream")
	}
}

func TestRerouteSelfAPIAllowsSameOrigin(t *testing.T) {
	upstream := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusOK)
	})

	req := httptest.NewRequest(http.MethodGet, "http://127.0.0.1:8899/api/mcp", nil)
	req.Header.Set("Origin", "http://127.0.0.1:8899")
	rec := httptest.NewRecorder()

	getRerouteHttpHandlerSelfAPI(upstream, "ns", "svc").ServeHTTP(rec, req)

	if rec.Code != http.StatusOK {
		t.Fatalf("expected the same origin to work, got %d", rec.Code)
	}
	if got := rec.Header().Get("Access-Control-Allow-Origin"); got != "http://127.0.0.1:8899" {
		t.Fatalf("expected the request origin to be echoed, got %q", got)
	}
	if got := rec.Header().Get("Access-Control-Allow-Credentials"); got != "true" {
		t.Fatalf("expected credentials to stay allowed for the same origin, got %q", got)
	}
}

func TestProxyFilterAcceptsOnlyLoopbackIPAndBindHost(t *testing.T) {
	tests := []struct {
		name      string
		proxyHost string
		host      string
		accepted  bool
	}{
		{name: "localhost", proxyHost: "127.0.0.1", host: "localhost:8899", accepted: true},
		{name: "ipv4 loopback", proxyHost: "127.0.0.1", host: "127.0.0.1:8899", accepted: true},
		{name: "ipv6 loopback", proxyHost: "127.0.0.1", host: "[::1]:8899", accepted: true},
		{name: "lan ip", proxyHost: "0.0.0.0", host: "192.168.1.10:8899", accepted: true},
		{name: "bind hostname", proxyHost: "kubeshark.internal", host: "kubeshark.internal:8899", accepted: true},
		{name: "dns rebinding", proxyHost: "127.0.0.1", host: "evil.example:8899", accepted: false},
		{name: "hex-only hostname", proxyHost: "127.0.0.1", host: "cafe:8899", accepted: false},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			upstreamCalled := false
			upstream := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				upstreamCalled = true
				w.WriteHeader(http.StatusOK)
			})

			req := httptest.NewRequest(http.MethodGet, "http://"+tc.host+"/api/mcp", nil)
			req.Header.Set("Origin", "http://"+tc.host)
			rec := httptest.NewRecorder()

			handler := getRerouteHttpHandlerSelfAPI(newProxyFilter(tc.proxyHost).HandlerFor(upstream), "ns", "svc")
			handler.ServeHTTP(rec, req)

			if upstreamCalled != tc.accepted {
				t.Fatalf("host %q: forwarded = %v, want %v (status %d)", tc.host, upstreamCalled, tc.accepted, rec.Code)
			}
		})
	}
}
