// Package fetch downloads web pages for research, refusing to contact
// internal network addresses (SSRF guard enforced at dial time).
package fetch

import (
	"context"
	"errors"
	"fmt"
	"io"
	"mime"
	"net"
	"net/http"
	"net/netip"
	"net/url"
	"strings"
	"syscall"
	"time"
)

var (
	ErrBlockedAddress     = errors.New("fetch: address not allowed")
	ErrUnsupportedContent = errors.New("fetch: unsupported content type")
)

type Options struct {
	Timeout      time.Duration // default 10s
	MaxBytes     int64         // default 2 << 20
	MaxRedirects int           // default 3
	UserAgent    string        // default "KnowledgeBaseResearchBot/1.0"
}

type Page struct{ URL, Title, Text string }

type Fetcher struct {
	opts   Options
	client *http.Client
	// allowAddr is a test hook: when non-nil it replaces the IP check.
	allowAddr func(hostport string) bool
}

func New(o Options) *Fetcher {
	if o.Timeout <= 0 {
		o.Timeout = 10 * time.Second
	}
	if o.MaxBytes <= 0 {
		o.MaxBytes = 2 << 20
	}
	if o.MaxRedirects <= 0 {
		o.MaxRedirects = 3
	}
	if o.UserAgent == "" {
		o.UserAgent = "KnowledgeBaseResearchBot/1.0"
	}
	f := &Fetcher{opts: o}
	dialer := &net.Dialer{Timeout: 5 * time.Second, Control: f.control}
	f.client = &http.Client{
		Timeout: o.Timeout,
		Transport: &http.Transport{
			// No proxy: a proxy would dial on our behalf and bypass the guard.
			Proxy:               nil,
			DialContext:         dialer.DialContext,
			TLSHandshakeTimeout: 5 * time.Second,
			DisableKeepAlives:   true,
		},
		CheckRedirect: func(req *http.Request, via []*http.Request) error {
			if len(via) > o.MaxRedirects {
				return fmt.Errorf("fetch: stopped after %d redirects", o.MaxRedirects)
			}
			return checkScheme(req.URL)
		},
	}
	return f
}

func (f *Fetcher) control(network, address string, _ syscall.RawConn) error {
	if f.allowAddr != nil {
		if !f.allowAddr(address) {
			return ErrBlockedAddress
		}
		return nil
	}
	host, _, err := net.SplitHostPort(address)
	if err != nil {
		return ErrBlockedAddress
	}
	ip := net.ParseIP(host)
	if ip == nil || IsBlockedIP(ip) {
		return ErrBlockedAddress
	}
	return nil
}

// blockedPrefixes are never dialled: special-purpose and non-public ranges,
// including those the net.IP helpers miss (CGNAT, benchmarking, NAT64...).
var blockedPrefixes = func() []netip.Prefix {
	var out []netip.Prefix
	for _, s := range []string{
		"0.0.0.0/8",      // "this network"
		"10.0.0.0/8",     // private
		"100.64.0.0/10",  // carrier-grade NAT
		"127.0.0.0/8",    // loopback
		"169.254.0.0/16", // link-local
		"172.16.0.0/12",  // private
		"192.0.0.0/24",   // IETF protocol assignments
		"192.168.0.0/16", // private
		"198.18.0.0/15",  // benchmarking
		"224.0.0.0/4",    // multicast
		"240.0.0.0/4",    // reserved, broadcast
		"::/128",         // unspecified
		"::1/128",        // loopback
		"64:ff9b::/96",   // NAT64
		"fc00::/7",       // unique local
		"fe80::/10",      // link-local
		"ff00::/8",       // multicast
	} {
		out = append(out, netip.MustParsePrefix(s))
	}
	return out
}()

// IsBlockedIP reports whether ip is loopback, private, link-local,
// unspecified, multicast or in another non-public range (see blockedPrefixes).
func IsBlockedIP(ip net.IP) bool {
	if ip == nil || ip.IsLoopback() || ip.IsPrivate() || ip.IsLinkLocalUnicast() ||
		ip.IsLinkLocalMulticast() || ip.IsUnspecified() || ip.IsMulticast() {
		return true
	}
	addr, ok := netip.AddrFromSlice(ip)
	if !ok {
		return true
	}
	addr = addr.Unmap()
	for _, p := range blockedPrefixes {
		if p.Contains(addr) {
			return true
		}
	}
	return false
}

func checkScheme(u *url.URL) error {
	if u.Scheme != "http" && u.Scheme != "https" {
		return fmt.Errorf("fetch: unsupported scheme %q", u.Scheme)
	}
	return nil
}

func (f *Fetcher) Fetch(ctx context.Context, rawURL string) (*Page, error) {
	u, err := url.Parse(rawURL)
	if err != nil {
		return nil, fmt.Errorf("fetch: invalid url: %w", err)
	}
	if err := checkScheme(u); err != nil {
		return nil, err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, rawURL, nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("User-Agent", f.opts.UserAgent)
	req.Header.Set("Accept", "text/html,application/xhtml+xml,text/plain;q=0.9")
	resp, err := f.client.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	if resp.StatusCode < 200 || resp.StatusCode > 299 {
		return nil, fmt.Errorf("fetch: unexpected status %d", resp.StatusCode)
	}
	mt, _, _ := mime.ParseMediaType(resp.Header.Get("Content-Type"))
	mt = strings.ToLower(mt)
	switch mt {
	case "text/html", "application/xhtml+xml", "text/plain":
	default:
		return nil, fmt.Errorf("%w: %q", ErrUnsupportedContent, mt)
	}
	data, err := io.ReadAll(io.LimitReader(resp.Body, f.opts.MaxBytes))
	if err != nil {
		return nil, err
	}
	final := resp.Request.URL
	if mt == "text/plain" {
		return &Page{URL: final.String(), Text: strings.TrimSpace(string(data))}, nil
	}
	title, text, err := extractText(data, final)
	if err != nil {
		return nil, err
	}
	return &Page{URL: final.String(), Title: title, Text: text}, nil
}
