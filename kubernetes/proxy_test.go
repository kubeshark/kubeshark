package kubernetes

import (
	"net/http"
	"net/http/httptest"
	"testing"
)

var testProxiedPath = getSelfHubProxiedHostAndPath("ns", "svc")

func TestRerouteSelfAPIRejectsForeignOrigin(t *testing.T) {
	for _, path := range []string{"/api/mcp", "/static/js/main.js", "/static/..%2Fapi/mcp"} {
		t.Run(path, func(t *testing.T) {
			upstreamCalled := false
			upstream := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				upstreamCalled = true
				w.WriteHeader(http.StatusOK)
			})

			req := httptest.NewRequest(http.MethodGet, "http://127.0.0.1:8899"+path, nil)
			req.Header.Set("Origin", "http://evil.example")
			rec := httptest.NewRecorder()

			getRerouteHttpHandlerSelfAPI(upstream, testProxiedPath).ServeHTTP(rec, req)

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
		})
	}
}

func TestRerouteSelfAPIAcceptsIdentityProviderFormPost(t *testing.T) {
	tests := []struct {
		name      string
		method    string
		path      string
		origin    string
		forwarded bool
	}{
		{name: "saml acs", method: http.MethodPost, path: "/saml/acs", origin: "https://idp.example", forwarded: true},
		{name: "saml acs opaque origin", method: http.MethodPost, path: "/saml/acs", origin: "null", forwarded: true},
		{name: "dex callback", method: http.MethodPost, path: "/dex/callback", origin: "https://idp.example", forwarded: true},
		{name: "saml acs read", method: http.MethodGet, path: "/saml/acs", origin: "https://idp.example", forwarded: false},
		{name: "saml acs preflight", method: http.MethodOptions, path: "/saml/acs", origin: "https://idp.example", forwarded: false},
		{name: "below saml acs", method: http.MethodPost, path: "/saml/acs/x", origin: "https://idp.example", forwarded: false},
		{name: "hub api", method: http.MethodPost, path: "/api/mcp", origin: "https://idp.example", forwarded: false},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			upstreamCalled := false
			upstream := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				upstreamCalled = true
				w.WriteHeader(http.StatusOK)
			})

			req := httptest.NewRequest(tc.method, "http://127.0.0.1:8899"+tc.path, nil)
			req.Header.Set("Origin", tc.origin)
			rec := httptest.NewRecorder()

			getRerouteHttpHandlerSelfAPI(upstream, testProxiedPath).ServeHTTP(rec, req)

			if upstreamCalled != tc.forwarded {
				t.Fatalf("%s %s from %q: forwarded = %v, want %v (status %d)", tc.method, tc.path, tc.origin, upstreamCalled, tc.forwarded, rec.Code)
			}
			if got := rec.Header().Get("Access-Control-Allow-Origin"); got != "" {
				t.Fatalf("a foreign origin was allowed to read the response: Access-Control-Allow-Origin = %q", got)
			}
		})
	}
}

func TestRerouteSelfAPIAllowsSameOrigin(t *testing.T) {
	upstream := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusOK)
	})

	req := httptest.NewRequest(http.MethodGet, "http://127.0.0.1:8899/api/mcp", nil)
	req.Header.Set("Origin", "http://127.0.0.1:8899")
	rec := httptest.NewRecorder()

	getRerouteHttpHandlerSelfAPI(upstream, testProxiedPath).ServeHTTP(rec, req)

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

func TestRerouteSelfAPIForwardsBrowserHost(t *testing.T) {
	forwardedHost := ""
	upstream := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		forwardedHost = r.Header.Get("X-Forwarded-Host")
	})

	req := httptest.NewRequest(http.MethodGet, "http://127.0.0.1:8899/api/ws", nil)
	req.Header.Set("Origin", "http://127.0.0.1:8899")
	req.Header.Set("X-Forwarded-Host", "evil.example")
	rec := httptest.NewRecorder()

	getRerouteHttpHandlerSelfAPI(upstream, testProxiedPath).ServeHTTP(rec, req)

	if forwardedHost != "127.0.0.1:8899" {
		t.Fatalf("X-Forwarded-Host = %q, want the host the browser connected to", forwardedHost)
	}
}

func TestRerouteSelfAPIConfinesPathToHubService(t *testing.T) {
	tests := []struct {
		name     string
		target   string
		wantPath string
	}{
		{name: "hub api", target: "/api/mcp", wantPath: testProxiedPath + "/api/mcp"},
		{name: "static asset", target: "/static/js/main.js", wantPath: testProxiedPath + "/static/js/main.js"},
		{name: "root", target: "/", wantPath: testProxiedPath + "/"},
		{name: "already proxied", target: testProxiedPath + "/static/js/main.js", wantPath: testProxiedPath + "/static/js/main.js"},
		{name: "proxy path as suffix", target: "/api/v1/namespaces/kube-system/pods/x/proxy" + testProxiedPath, wantPath: testProxiedPath + "/api/v1/namespaces/kube-system/pods/x/proxy" + testProxiedPath},
		{name: "proxy path lookalike", target: testProxiedPath + "x", wantPath: testProxiedPath + testProxiedPath + "x"},
		{name: "encoded traversal", target: "/static/..%2F..%2F..%2F..%2F..%2F..%2F..%2Fapi/v1/secrets"},
		{name: "encoded dots", target: "/%2e%2e/%2e%2e/api/v1/secrets"},
		{name: "traversal after proxy path", target: testProxiedPath + "/../../../../../../api/v1/secrets"},
		{name: "current dir segment", target: "/./api/mcp"},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			forwardedPath := ""
			upstream := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				forwardedPath = r.URL.Path
				w.WriteHeader(http.StatusOK)
			})

			req := httptest.NewRequest(http.MethodGet, "http://127.0.0.1:8899"+tc.target, nil)
			rec := httptest.NewRecorder()

			handler := getRerouteHttpHandlerSelfAPI(newProxyFilter("127.0.0.1", testProxiedPath).HandlerFor(upstream), testProxiedPath)
			handler.ServeHTTP(rec, req)

			if tc.wantPath == "" {
				if forwardedPath != "" || rec.Code != http.StatusBadRequest {
					t.Fatalf("target %q: forwarded as %q with status %d, want refused with 400", tc.target, forwardedPath, rec.Code)
				}
				return
			}
			if forwardedPath != tc.wantPath {
				t.Fatalf("target %q: forwarded as %q (status %d), want %q", tc.target, forwardedPath, rec.Code, tc.wantPath)
			}
		})
	}
}

func TestProxyFilterRejectsPathsOutsideHubService(t *testing.T) {
	for _, path := range []string{"/api/v1/secrets", "/api/v1/namespaces/kube-system/pods/x/proxy" + testProxiedPath, testProxiedPath + "x"} {
		t.Run(path, func(t *testing.T) {
			upstreamCalled := false
			upstream := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				upstreamCalled = true
			})

			req := httptest.NewRequest(http.MethodGet, "http://127.0.0.1:8899"+path, nil)
			rec := httptest.NewRecorder()

			newProxyFilter("127.0.0.1", testProxiedPath).HandlerFor(upstream).ServeHTTP(rec, req)

			if upstreamCalled || rec.Code != http.StatusForbidden {
				t.Fatalf("path %q: forwarded = %v, status %d, want refused with 403", path, upstreamCalled, rec.Code)
			}
		})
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

			handler := getRerouteHttpHandlerSelfAPI(newProxyFilter(tc.proxyHost, testProxiedPath).HandlerFor(upstream), testProxiedPath)
			handler.ServeHTTP(rec, req)

			if upstreamCalled != tc.accepted {
				t.Fatalf("host %q: forwarded = %v, want %v (status %d)", tc.host, upstreamCalled, tc.accepted, rec.Code)
			}
		})
	}
}
