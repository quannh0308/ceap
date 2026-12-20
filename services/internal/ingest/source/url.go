package source

import (
	"context"
	"errors"
	"fmt"
	"net"
	"net/http"
	"net/netip"
	"net/url"
	"path"
	"strconv"
	"time"
)

const (
	URLPartSize      = int64(128) << 20
	StreamMaxBytes   = int64(20) << 30
	URLMaxBytes      = int64(1) << 40
	maxRedirects     = 3
	urlHeadTimeout   = 90 * time.Second
	partFetchTimeout = 10 * time.Minute
)

var (
	ErrPrivateAddress = errors.New("the URL resolves to a private, loopback or link-local address")
	ErrNotHTTPS       = errors.New("the URL is not https")
	ErrURLTooLarge    = errors.New("the file is larger than the import limit")
	ErrURLStatus      = errors.New("the server did not answer 200 or 206")
	cgnat             = netip.MustParsePrefix("100.64.0.0/10")
)

// Resolver looks up a host's addresses.
type Resolver interface {
	LookupNetIP(ctx context.Context, network, host string) ([]netip.Addr, error)
}

// IsPublic reports whether an address may be fetched: not private, loopback, link-local, unique-local or unspecified.
func IsPublic(a netip.Addr) bool {
	a = a.Unmap()
	return a.IsValid() && a.IsGlobalUnicast() && !a.IsPrivate() && !a.IsLoopback() && !a.IsLinkLocalUnicast() && !cgnat.Contains(a)
}

// SafeDialer dials only public addresses, and dials the address it checked, so a second DNS answer cannot redirect it.
type SafeDialer struct {
	Resolver Resolver
	Dialer   *net.Dialer
}

func (d SafeDialer) DialContext(ctx context.Context, network, addr string) (net.Conn, error) {
	host, port, err := net.SplitHostPort(addr)
	if err != nil {
		return nil, fmt.Errorf("dial %s: %w", addr, err)
	}
	ips, err := d.Resolver.LookupNetIP(ctx, "ip", host)
	if err != nil {
		return nil, fmt.Errorf("resolve %s: %w", host, err)
	}
	for _, ip := range ips {
		if !IsPublic(ip) {
			return nil, fmt.Errorf("%w: %s is %s", ErrPrivateAddress, host, ip)
		}
	}
	if len(ips) == 0 {
		return nil, fmt.Errorf("resolve %s: no address", host)
	}
	return d.Dialer.DialContext(ctx, network, net.JoinHostPort(ips[0].String(), port))
}

// NewSafeClient is an https client that refuses private addresses and plain http, also after a redirect.
func NewSafeClient(r Resolver, transport *http.Transport) *http.Client {
	transport.DialContext = SafeDialer{Resolver: r, Dialer: &net.Dialer{Timeout: 10 * time.Second}}.DialContext
	transport.Proxy = nil
	return &http.Client{
		Transport: transport,
		CheckRedirect: func(req *http.Request, via []*http.Request) error {
			if len(via) > maxRedirects {
				return fmt.Errorf("more than %d redirects", maxRedirects)
			}
			if req.URL.Scheme != "https" {
				return fmt.Errorf("%w: a redirect goes to %s", ErrNotHTTPS, req.URL.Scheme)
			}
			return nil
		},
	}
}

// Remote is what one HEAD says about a URL.
type Remote struct {
	URL          string `json:"url"`
	Asked        string `json:"asked,omitempty"`
	Length       int64  `json:"length"`
	Ranges       bool   `json:"ranges"`
	ETag         string `json:"etag,omitempty"`
	LastModified string `json:"lastModified,omitempty"`
}

func HeadURL(ctx context.Context, client *http.Client, raw string) (Remote, error) {
	if u, err := url.Parse(raw); err != nil || u.Scheme != "https" {
		return Remote{}, ErrNotHTTPS
	}
	ctx, cancel := context.WithTimeout(ctx, urlHeadTimeout)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodHead, raw, http.NoBody)
	if err != nil {
		return Remote{}, fmt.Errorf("head %s: %w", raw, err)
	}
	resp, err := client.Do(req)
	if err != nil {
		return Remote{}, fmt.Errorf("head %s: %w", raw, err)
	}
	_ = resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return Remote{}, fmt.Errorf("%w: head %s answered %d", ErrURLStatus, raw, resp.StatusCode)
	}
	length, _ := strconv.ParseInt(resp.Header.Get("Content-Length"), 10, 64)
	return Remote{URL: resp.Request.URL.String(), Asked: raw, Length: length, Ranges: resp.Header.Get("Accept-Ranges") == "bytes" && length > 0,
		ETag: resp.Header.Get("ETag"), LastModified: resp.Header.Get("Last-Modified")}, nil
}

// PlanURL splits a ranged file into parts of 128 MiB or more, or plans one streamed copy when the server takes no ranges.
func PlanURL(r Remote, dataset string, version int) (Plan, error) {
	return planURLWith(r, dataset, version, func(name string) bool { return DetectFormat(name) != "" })
}

func planURLWith(r Remote, dataset string, version int, accepts func(string) bool) (Plan, error) {
	if r.Length > URLMaxBytes {
		return Plan{}, fmt.Errorf("%w: %d bytes, the limit is %d", ErrURLTooLarge, r.Length, URLMaxBytes)
	}
	name := r.FileName()
	if !accepts(name) {
		return Plan{}, fmt.Errorf("%w: %s", ErrNoObjects, name)
	}
	dest := DataPrefix(dataset, version) + name
	if !r.Ranges {
		return Plan{Items: []Item{{Op: "urlstream", Key: r.URL, ETag: r.ETag, Since: r.LastModified, Dest: dest, Size: r.Length}}, Completes: []Complete{}}, nil
	}
	part := partSizeFrom(URLPartSize, r.Length)
	n := int((r.Length + part - 1) / part)
	p := Plan{Completes: []Complete{{Key: r.URL, Dest: dest, Size: r.Length, Parts: n, PartSize: part}}}
	for i := 1; i <= n; i++ {
		lo, hi := int64(i-1)*part, min(int64(i)*part, r.Length)-1
		p.Items = append(p.Items, Item{Op: "urlpart", Key: r.URL, ETag: r.ETag, Since: r.LastModified, Dest: dest, Size: hi - lo + 1, Part: i, Range: fmt.Sprintf("bytes=%d-%d", lo, hi)})
	}
	return p, nil
}

// FileName is the name the file keeps: the one in the URL the person gave, unless only the URL it redirects to names a
// known format, as a download link that redirects to a content hash does not.
func (r Remote) FileName() string {
	asked := path.Base(mustPath(r.Asked))
	if r.Asked != "" && DetectFormat(asked) != "" {
		return asked
	}
	return path.Base(mustPath(r.URL))
}

func mustPath(raw string) string {
	u, err := url.Parse(raw)
	if err != nil {
		return raw
	}
	return u.Path
}
