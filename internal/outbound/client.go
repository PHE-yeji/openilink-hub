// Package outbound provides the HTTP policy for App callbacks and reply media.
package outbound

import (
	"context"
	"fmt"
	"net"
	"net/http"
	"net/netip"
	"os"
	"strconv"
	"strings"
	"time"
)

const allowlistEnv = "APP_ALLOWED_PRIVATE_HOSTS"

type lookupFunc func(context.Context, string) ([]net.IPAddr, error)
type dialFunc func(context.Context, string, string) (net.Conn, error)

// ValidateEnvironment checks the operator allowlist at startup. Each entry must
// be an exact host:port (IPv6 uses [address]:port); wildcards are not supported.
func ValidateEnvironment() error {
	_, err := parseAllowlist(os.Getenv(allowlistEnv))
	return err
}

// NewClient creates a bounded App client with no redirects or inherited proxy.
// Invalid operator configuration fails closed even outside the main entrypoint.
// Configuration is read from the process environment, never from App settings.
func NewClient(timeout time.Duration) *http.Client {
	dialer := &net.Dialer{Timeout: 10 * time.Second, KeepAlive: 30 * time.Second}
	c, err := newClient(timeout, os.Getenv(allowlistEnv), net.DefaultResolver.LookupIPAddr, dialer.DialContext)
	if err != nil {
		return &http.Client{Timeout: timeout, Transport: &policyTransport{configErr: err}}
	}
	return c
}

func newClient(timeout time.Duration, raw string, lookup lookupFunc, dial dialFunc) (*http.Client, error) {
	allowed, err := parseAllowlist(raw)
	if err != nil {
		return nil, err
	}
	transport := &http.Transport{
		// Proxy is deliberately nil: proxies would bypass destination DNS checks.
		DialContext: func(ctx context.Context, network, address string) (net.Conn, error) {
			host, port, err := net.SplitHostPort(address)
			if err != nil {
				return nil, fmt.Errorf("outbound: invalid address: %w", err)
			}
			endpoint, err := normalizeEndpoint(address)
			if err != nil {
				return nil, err
			}
			ips, err := lookup(ctx, host)
			if err != nil {
				return nil, fmt.Errorf("outbound: DNS lookup: %w", err)
			}
			if len(ips) == 0 {
				return nil, fmt.Errorf("outbound: no addresses for %s", host)
			}
			// Check the entire answer before dialing any address. Never resolve the
			// hostname a second time: dial only the validated, pinned IPs below.
			for _, ip := range ips {
				addr, ok := netip.AddrFromSlice(ip.IP)
				addr = addr.Unmap()
				if !ok || ip.Zone != "" || addr.IsUnspecified() || addr.IsMulticast() || addr == netip.MustParseAddr("255.255.255.255") {
					return nil, fmt.Errorf("outbound: invalid destination for %s", host)
				}
				if !allowed[endpoint] && !isPublic(addr) {
					return nil, fmt.Errorf("outbound: blocked non-public address %s for %s", addr, host)
				}
			}
			var dialErr error
			for _, ip := range ips {
				conn, err := dial(ctx, network, net.JoinHostPort(ip.IP.String(), port))
				if err == nil {
					return conn, nil
				}
				dialErr = err
				if ctx.Err() != nil {
					break
				}
			}
			return nil, dialErr
		},
		TLSHandshakeTimeout:   10 * time.Second,
		ResponseHeaderTimeout: 30 * time.Second,
		IdleConnTimeout:       30 * time.Second,
		MaxIdleConns:          16,
		MaxIdleConnsPerHost:   2,
	}
	return &http.Client{
		Timeout:       timeout,
		Transport:     &policyTransport{transport: transport},
		CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
	}, nil
}

type policyTransport struct {
	transport *http.Transport
	configErr error
}

func (p *policyTransport) RoundTrip(req *http.Request) (*http.Response, error) {
	var err error
	switch {
	case p.configErr != nil:
		err = p.configErr
	case req.URL.Scheme != "http" && req.URL.Scheme != "https":
		err = fmt.Errorf("outbound: only HTTP(S) URLs are allowed")
	case req.URL.User != nil || req.URL.Hostname() == "" || strings.Contains(req.URL.Hostname(), "%"):
		err = fmt.Errorf("outbound: URL must have a host and no userinfo or zone")
	}
	if err != nil {
		if req.Body != nil {
			req.Body.Close()
		}
		return nil, err
	}
	return p.transport.RoundTrip(req)
}

func (p *policyTransport) CloseIdleConnections() {
	if p.transport != nil {
		p.transport.CloseIdleConnections()
	}
}

func parseAllowlist(raw string) (map[string]bool, error) {
	allowed := make(map[string]bool)
	if strings.TrimSpace(raw) == "" {
		return allowed, nil
	}
	for _, entry := range strings.Split(raw, ",") {
		endpoint, err := normalizeEndpoint(strings.TrimSpace(entry))
		if err != nil {
			return nil, fmt.Errorf("%s: %w", allowlistEnv, err)
		}
		allowed[endpoint] = true
	}
	return allowed, nil
}

func normalizeEndpoint(raw string) (string, error) {
	host, port, err := net.SplitHostPort(raw)
	if err != nil || host == "" || strings.ContainsAny(host, "*/@?#% \\") {
		return "", fmt.Errorf("outbound: expected exact host:port, got %q", raw)
	}
	n, err := strconv.Atoi(port)
	if err != nil || n < 1 || n > 65535 || strings.Trim(port, "0123456789") != "" {
		return "", fmt.Errorf("outbound: invalid port in %q", raw)
	}
	if ip, err := netip.ParseAddr(host); err == nil {
		if ip.Zone() != "" {
			return "", fmt.Errorf("outbound: address zones are not allowed")
		}
		host = ip.Unmap().String()
	} else {
		for _, label := range strings.Split(strings.TrimSuffix(host, "."), ".") {
			if label == "" || len(label) > 63 || label[0] == '-' || label[len(label)-1] == '-' {
				return "", fmt.Errorf("outbound: invalid hostname %q", host)
			}
			for _, c := range label {
				if !(c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z' || c >= '0' && c <= '9' || c == '-') {
					return "", fmt.Errorf("outbound: invalid hostname %q", host)
				}
			}
		}
	}
	return net.JoinHostPort(strings.ToLower(host), strconv.Itoa(n)), nil
}

// IsGlobalUnicast also includes private and special-use ranges. Exclude those
// explicitly; IPv6 is limited to currently allocated global unicast space.
var nonPublic = []netip.Prefix{
	netip.MustParsePrefix("0.0.0.0/8"), netip.MustParsePrefix("100.64.0.0/10"),
	netip.MustParsePrefix("192.0.0.0/24"), netip.MustParsePrefix("192.0.2.0/24"),
	netip.MustParsePrefix("192.88.99.0/24"), netip.MustParsePrefix("198.18.0.0/15"),
	netip.MustParsePrefix("198.51.100.0/24"), netip.MustParsePrefix("203.0.113.0/24"),
	netip.MustParsePrefix("240.0.0.0/4"), netip.MustParsePrefix("2001::/23"),
	netip.MustParsePrefix("2001:db8::/32"), netip.MustParsePrefix("2002::/16"),
	netip.MustParsePrefix("3fff::/20"),
}

func isPublic(ip netip.Addr) bool {
	if !ip.IsGlobalUnicast() || ip.IsPrivate() || ip.IsLoopback() || ip.IsLinkLocalUnicast() {
		return false
	}
	if ip.Is6() && !netip.MustParsePrefix("2000::/3").Contains(ip) {
		return false
	}
	for _, prefix := range nonPublic {
		if prefix.Contains(ip) {
			return false
		}
	}
	return true
}
