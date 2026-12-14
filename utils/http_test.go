package utils

import (
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

func TestHubHTTPClientRedirects(t *testing.T) {
	factories := []struct {
		name      string
		token     string
		newClient func() *http.Client
	}{
		{"license", "", func() *http.Client { return NewHubHTTPClient(time.Second, "test-license") }},
		{"fixed token", "test-token", func() *http.Client {
			return NewHubHTTPClientWithToken(time.Second, "test-token", "test-license")
		}},
		{"fixed token fallback", "", func() *http.Client {
			return NewHubHTTPClientWithToken(time.Second, "", "test-license")
		}},
		{"token source", "test-token", func() *http.Client {
			return NewHubHTTPClientWithTokenSource(time.Second, func() string { return "test-token" }, "test-license")
		}},
		{"token source fallback", "", func() *http.Client {
			return NewHubHTTPClientWithTokenSource(time.Second, func() string { return "" }, "test-license")
		}},
		{"download token", "test-token", func() *http.Client {
			return &http.Client{
				CheckRedirect: CheckHubRedirect,
				Transport:     HubAuthTransportWithTokenSource(func() string { return "test-token" }, "test-license", http.DefaultTransport),
			}
		}},
		{"download fallback", "", func() *http.Client {
			return &http.Client{
				CheckRedirect: CheckHubRedirect,
				Transport:     HubAuthTransportWithTokenSource(nil, "test-license", http.DefaultTransport),
			}
		}},
	}
	type redirectCase struct {
		name        string
		status      int
		crossOrigin bool
	}
	var cases []redirectCase
	for _, status := range []int{http.StatusMovedPermanently, http.StatusTemporaryRedirect, http.StatusPermanentRedirect} {
		cases = append(cases,
			redirectCase{http.StatusText(status) + "/same origin", status, false},
			redirectCase{http.StatusText(status) + "/different port", status, true},
		)
	}
	for _, factory := range factories {
		for _, rc := range cases {
			t.Run(factory.name+"/"+rc.name, func(t *testing.T) {
				var destinationRequests atomic.Int32
				destination := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
					destinationRequests.Add(1)
					if got := r.Header.Get(CLI_AUTH_HEADER); got != factory.token {
						t.Errorf("token = %q, want %q", got, factory.token)
					}
					wantLicense := ""
					if factory.token == "" {
						wantLicense = "test-license"
					}
					if got := r.Header.Get(LICENSE_KEY_HEADER); got != wantLicense {
						t.Errorf("license = %q, want %q", got, wantLicense)
					}
					if rc.status == http.StatusTemporaryRedirect || rc.status == http.StatusPermanentRedirect {
						body, err := io.ReadAll(r.Body)
						if err != nil || r.Method != http.MethodPost || string(body) != "tool-call" {
							t.Errorf("redirected tool call: method=%s body=%q err=%v", r.Method, body, err)
						}
					}
					w.WriteHeader(http.StatusNoContent)
				})
				target := httptest.NewServer(destination)
				defer target.Close()
				hub := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
					if r.URL.Path == "/done" {
						destination.ServeHTTP(w, r)
						return
					}
					location := "/done"
					if rc.crossOrigin {
						location = target.URL + "/done"
					}
					http.Redirect(w, r, location, rc.status)
				}))
				defer hub.Close()

				resp, err := factory.newClient().Post(hub.URL+"/redirect", "application/json", strings.NewReader("tool-call"))
				if resp != nil {
					defer resp.Body.Close()
				}
				if rc.crossOrigin {
					if !errors.Is(err, ErrRedirectOutsideHub) {
						t.Fatalf("cross-origin request error = %v", err)
					}
					if got := destinationRequests.Load(); got != 0 {
						t.Fatalf("cross-origin destination received %d requests", got)
					}
					return
				}
				if err != nil {
					t.Fatal(err)
				}
				if resp.StatusCode != http.StatusNoContent || destinationRequests.Load() != 1 {
					t.Fatalf("same-origin redirect: status=%d destination requests=%d", resp.StatusCode, destinationRequests.Load())
				}
			})
		}
	}
}

func TestHubHTTPClientFollowsHTTPSUpgrade(t *testing.T) {
	var got http.Header
	client := NewHubHTTPClientWithToken(time.Second, "test-token", "test-license")
	client.Transport.(*hubAuthRoundTripper).base = roundTripFunc(func(r *http.Request) *http.Response {
		if r.URL.Scheme == "http" {
			return redirectResponse(r, http.StatusPermanentRedirect, "https://hub.example/done")
		}
		got = r.Header.Clone()
		return &http.Response{StatusCode: http.StatusNoContent, Body: http.NoBody, Request: r}
	})

	resp, err := client.Post("http://hub.example/api", "application/json", strings.NewReader("tool-call"))
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	if resp.StatusCode != http.StatusNoContent || got.Get(CLI_AUTH_HEADER) != "test-token" {
		t.Fatalf("upgrade: status=%d token=%q", resp.StatusCode, got.Get(CLI_AUTH_HEADER))
	}
}

type roundTripFunc func(*http.Request) *http.Response

func (f roundTripFunc) RoundTrip(r *http.Request) (*http.Response, error) {
	return f(r), nil
}

func redirectResponse(r *http.Request, status int, location string) *http.Response {
	return &http.Response{
		StatusCode: status,
		Header:     http.Header{"Location": {location}},
		Body:       http.NoBody,
		Request:    r,
	}
}

func TestCheckHubRedirect(t *testing.T) {
	type outcome int
	const (
		follow outcome = iota
		refuse
		sso
	)
	tests := []struct {
		name   string
		chain  []string
		status int
		want   outcome
	}{
		{"different hostname", []string{"https://hub.example/api", "https://other.example/api"}, http.StatusTemporaryRedirect, refuse},
		{"subdomain", []string{"https://hub.example/api", "https://child.hub.example/api"}, http.StatusTemporaryRedirect, refuse},
		{"different port", []string{"https://hub.example/api", "https://hub.example:444/api"}, http.StatusPermanentRedirect, refuse},
		{"HTTPS downgrade", []string{"https://hub.example/api", "http://hub.example/api"}, http.StatusMovedPermanently, refuse},
		{"HTTPS downgrade keeping port", []string{"https://hub.example/api", "http://hub.example:443/api"}, http.StatusMovedPermanently, refuse},
		{"HTTP upgrade", []string{"http://hub.example/api", "https://hub.example/api"}, http.StatusMovedPermanently, follow},
		{"HTTP upgrade explicit ports", []string{"http://hub.example:80/api", "https://hub.example:443/api"}, http.StatusPermanentRedirect, follow},
		{"HTTP upgrade to other host", []string{"http://hub.example/api", "https://other.example/api"}, http.StatusMovedPermanently, refuse},
		{"HTTP upgrade to custom port", []string{"http://hub.example/api", "https://hub.example:8443/api"}, http.StatusMovedPermanently, refuse},
		{"HTTP upgrade keeping port", []string{"http://hub.example/api", "https://hub.example:80/api"}, http.StatusMovedPermanently, refuse},
		{"HTTP upgrade from custom port", []string{"http://hub.example:8080/api", "https://hub.example/api"}, http.StatusMovedPermanently, refuse},
		{"upgrade then other host", []string{"http://hub.example/api", "https://hub.example/api", "https://other.example/api"}, http.StatusTemporaryRedirect, refuse},
		{"upgrade then downgrade", []string{"http://hub.example/api", "https://hub.example/api", "http://hub.example/api"}, http.StatusTemporaryRedirect, refuse},
		{"upgrade then same origin", []string{"http://hub.example/api", "https://hub.example/api", "https://hub.example/done"}, http.StatusTemporaryRedirect, follow},
		{"default HTTPS port", []string{"https://hub.example/api", "https://hub.example:443/done"}, http.StatusTemporaryRedirect, follow},
		{"default HTTP port", []string{"http://hub.example:80/api", "http://hub.example/done"}, http.StatusPermanentRedirect, follow},
		{"hostname case", []string{"https://HUB.example/api", "https://hub.EXAMPLE/done"}, http.StatusMovedPermanently, follow},
		{"IPv6 default port", []string{"http://[::1]:80/api", "http://[::1]/done"}, http.StatusTemporaryRedirect, follow},
		{"same-origin SSO", []string{"https://hub.example/api", "https://hub.example/login"}, http.StatusFound, sso},
		{"external SSO", []string{"https://hub.example/api", "https://login.example/"}, http.StatusSeeOther, sso},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			var via []*http.Request
			for _, u := range test.chain {
				req, err := http.NewRequest(http.MethodGet, u, nil)
				if err != nil {
					t.Fatal(err)
				}
				via = append(via, req)
			}
			redirect := via[len(via)-1]
			via = via[:len(via)-1]
			redirect.Response = &http.Response{StatusCode: test.status}
			err := CheckHubRedirect(redirect, via)
			switch test.want {
			case follow:
				if err != nil {
					t.Fatalf("redirect rejected: %v", err)
				}
			case refuse:
				if !errors.Is(err, ErrRedirectOutsideHub) {
					t.Fatalf("redirect not refused: %v", err)
				}
			case sso:
				if !errors.Is(err, http.ErrUseLastResponse) || !IsAuthRequired(redirect.Response) {
					t.Fatalf("SSO response not preserved: %v", err)
				}
			}
		})
	}
}
