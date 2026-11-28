// Package feeds fetches RSS/Atom feeds for the gather. Feed URLs come
// from the operator's reading_sources.md, but the reader still refuses
// to connect to non-public addresses (loopback, private ranges,
// link-local including cloud metadata, CGNAT/Tailscale, multicast), the
// same guard forager applies, checked on every connection, so a
// redirect or a DNS answer can't reach the host's own network.
package feeds

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"strings"
	"syscall"
	"time"
)

// MaxBody caps a feed (5 MiB; feeds are small).
const MaxBody = 5 << 20

// userAgent is the workflow's, so feeds see the same client as before.
const userAgent = "Mozilla/5.0 (compatible; ScheffReader/2.0)"

var errBlocked = errors.New("blocked non-public address")

var cgnat = &net.IPNet{IP: net.IPv4(100, 64, 0, 0), Mask: net.CIDRMask(10, 32)}

// public reports whether ip is a routable public address.
func public(ip net.IP) bool {
	if ip == nil {
		return false
	}
	if v4 := ip.To4(); v4 != nil {
		ip = v4
	}
	return !(ip.IsLoopback() || ip.IsPrivate() || ip.IsLinkLocalUnicast() || ip.IsLinkLocalMulticast() ||
		ip.IsMulticast() || ip.IsUnspecified() || ip.IsInterfaceLocalMulticast() || cgnat.Contains(ip) ||
		ip.Equal(net.IPv4bcast) || (len(ip) == 4 && ip[0] == 0))
}

// Fetcher gets feeds.
type Fetcher struct {
	client *http.Client
}

// New returns a Fetcher. allowPrivate disables the address guard (local
// development and tests only).
func New(allowPrivate bool) *Fetcher {
	dialer := &net.Dialer{Timeout: 10 * time.Second}
	if !allowPrivate {
		dialer.Control = func(_, address string, _ syscall.RawConn) error {
			host, _, err := net.SplitHostPort(address)
			if err != nil {
				return err
			}
			if !public(net.ParseIP(host)) {
				return fmt.Errorf("%w: %s", errBlocked, host)
			}
			return nil
		}
	}
	transport := &http.Transport{
		Proxy:               nil, // never via an environment proxy
		DialContext:         dialer.DialContext,
		TLSHandshakeTimeout: 10 * time.Second,
		MaxIdleConns:        10,
		IdleConnTimeout:     30 * time.Second,
	}
	return &Fetcher{client: &http.Client{
		Timeout:   20 * time.Second,
		Transport: transport,
		CheckRedirect: func(req *http.Request, via []*http.Request) error {
			if len(via) >= 5 {
				return errors.New("too many redirects")
			}
			return nil
		},
	}}
}

// Get fetches url and returns the final status and body (capped).
func (f *Fetcher) Get(ctx context.Context, url string) (int, string, error) {
	if !strings.HasPrefix(url, "http://") && !strings.HasPrefix(url, "https://") {
		return 0, "", errors.New("feed URL must be http(s)")
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
	if err != nil {
		return 0, "", err
	}
	req.Header.Set("User-Agent", userAgent)
	resp, err := f.client.Do(req)
	if err != nil {
		if errors.Is(err, errBlocked) {
			return 0, "", errBlocked
		}
		return 0, "", err
	}
	defer resp.Body.Close()
	b, err := io.ReadAll(io.LimitReader(resp.Body, MaxBody))
	if err != nil {
		return resp.StatusCode, "", err
	}
	return resp.StatusCode, string(b), nil
}
