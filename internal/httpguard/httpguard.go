// Package httpguard supplies bounded HTTP reads and secure outbound defaults.
package httpguard

import (
	"crypto/tls"
	"errors"
	"fmt"
	"io"
	"math"
	"net"
	"net/http"
	"net/netip"
	"net/url"
	"strings"
	"time"
)

var ErrResponseTooLarge = errors.New("HTTP response body exceeds size limit")

// Endpoint validates a trusted service URL. Plain HTTP is available for
// loopback development servers when permitLoopback is set.
func Endpoint(raw string, permitLoopback bool) (*url.URL, error) {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return nil, errors.New("endpoint URL is required")
	}
	u, err := url.Parse(raw)
	if err != nil || u.Hostname() == "" || u.User != nil || u.Opaque != "" || strings.Contains(raw, "#") {
		hint := ""
		if !strings.Contains(raw, "://") {
			hint = fmt.Sprintf(" (missing scheme; try \"https://%s\")", raw)
		}
		return nil, fmt.Errorf("endpoint must be an absolute URL without credentials or fragments%s", hint)
	}
	if u.Scheme == "https" {
		return u, nil
	}
	ip, _ := netip.ParseAddr(u.Hostname())
	if permitLoopback && u.Scheme == "http" && (ip.IsLoopback() || strings.EqualFold(u.Hostname(), "localhost")) {
		return u, nil
	}
	switch u.Scheme {
	case "http":
		return nil, errors.New("endpoint requires HTTPS (plain HTTP is only allowed for loopback development servers)")
	case "htps", "httpss", "hhtps":
		return nil, fmt.Errorf("endpoint scheme %q looks like a typo for \"https\"", u.Scheme)
	default:
		return nil, fmt.Errorf("endpoint requires HTTPS, got scheme %q", u.Scheme)
	}
}

var transport = &http.Transport{
	Proxy:                  http.ProxyFromEnvironment,
	DialContext:            (&net.Dialer{Timeout: 10 * time.Second, KeepAlive: 30 * time.Second}).DialContext,
	ForceAttemptHTTP2:      true,
	TLSClientConfig:        &tls.Config{MinVersion: tls.VersionTLS12},
	TLSHandshakeTimeout:    10 * time.Second,
	MaxIdleConns:           100,
	MaxIdleConnsPerHost:    10,
	IdleConnTimeout:        90 * time.Second,
	ExpectContinueTimeout:  time.Second,
	MaxResponseHeaderBytes: 64 << 10,
}

// Client uses a private shared connection pool and refuses redirects.
// A caller-supplied round tripper is responsible for its own TLS policy.
func Client(timeout time.Duration, rt http.RoundTripper) *http.Client {
	if rt == nil {
		rt = transport
	}
	return &http.Client{
		Timeout:   timeout,
		Transport: rt,
		CheckRedirect: func(*http.Request, []*http.Request) error {
			return http.ErrUseLastResponse
		},
	}
}

// ReadBody reads exactly one bounded HTTP body and detects truncated inputs.
func ReadBody(src io.Reader, limit int64) ([]byte, error) {
	limit = min(limit, math.MaxInt64-1)
	body, err := io.ReadAll(io.LimitReader(src, limit+1))
	if err != nil {
		return nil, err
	}
	if int64(len(body)) > limit {
		return nil, ErrResponseTooLarge
	}
	return body, nil
}
