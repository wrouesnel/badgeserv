package api

import (
	"context"
	"fmt"
	"net"
	"net/http"
	"net/netip"
	"net/url"
	"sync"
	"syscall"

	"github.com/go-resty/resty/v2"
	"github.com/pkg/errors"
)

// MaxResponseBytes is the largest target response read, in bytes.
const MaxResponseBytes = 1 << 20

var (
	ErrTargetScheme     = errors.New("target must be an http or https URL")
	ErrTargetNotAllowed = errors.New("target address is not allowed: it is loopback, private, link-local or otherwise not public")
	ErrTargetStatus     = errors.New("target responded with an error status")
)

// cgnat is the shared address space (RFC 6598), which isn't public.
//
//nolint:gochecknoglobals
var cgnat = netip.MustParsePrefix("100.64.0.0/10")

// isPublicAddr reports whether addr is a public unicast address.
func isPublicAddr(addr netip.Addr) bool {
	addr = addr.Unmap()
	return addr.IsGlobalUnicast() && !addr.IsPrivate() && !cgnat.Contains(addr)
}

// checkPublicHost resolves host and fails unless every address is public.
func checkPublicHost(ctx context.Context, host string) error {
	addrs, err := net.DefaultResolver.LookupNetIP(ctx, "ip", host)
	if err != nil {
		return errors.Wrap(err, "resolving target")
	}
	for _, addr := range addrs {
		if !isPublicAddr(addr) {
			return ErrTargetNotAllowed
		}
	}
	return nil
}

// publicOnlyControl is a net.Dialer Control function which refuses to connect
// to an address that isn't public. It sees each address actually dialed, after
// name resolution, so DNS can't be used to slip past it.
func publicOnlyControl(_ string, address string, _ syscall.RawConn) error {
	addrPort, err := netip.ParseAddrPort(address)
	if err != nil || !isPublicAddr(addrPort.Addr()) {
		return ErrTargetNotAllowed
	}
	return nil
}

// proxyAddr is the host:port a transport dials to reach proxyURL.
func proxyAddr(proxyURL *url.URL) string {
	if proxyURL.Port() != "" {
		return proxyURL.Host
	}
	port := map[string]string{"http": "80", "https": "443", "socks5": "1080", "socks5h": "1080"}[proxyURL.Scheme]
	return net.JoinHostPort(proxyURL.Hostname(), port)
}

// guardedTransport refuses requests to addresses that aren't public. Direct
// connections are checked as they're dialed. A request through a proxy can't
// be checked that way, so its host is resolved and checked first; the proxy
// itself may be on a private address.
type guardedTransport struct {
	*http.Transport
}

func newGuardedTransport(base *http.Transport) guardedTransport {
	guarded := guardedTransport{base}
	directDialer := &net.Dialer{Control: publicOnlyControl} //nolint:exhaustruct
	proxyDialer := &net.Dialer{}                            //nolint:exhaustruct
	baseProxy := base.Proxy
	// The proxies used, by the address dialed to reach them. Proxy and
	// DialContext run on different goroutines.
	var proxies sync.Map
	base.Proxy = func(req *http.Request) (*url.URL, error) {
		proxyURL, err := baseProxy(req)
		if proxyURL != nil {
			proxies.Store(proxyAddr(proxyURL), true)
		}
		return proxyURL, err //nolint:wrapcheck
	}
	base.DialContext = func(ctx context.Context, network, address string) (net.Conn, error) {
		if _, ok := proxies.Load(address); ok {
			return proxyDialer.DialContext(ctx, network, address)
		}
		return directDialer.DialContext(ctx, network, address)
	}
	return guarded
}

func (t guardedTransport) RoundTrip(req *http.Request) (*http.Response, error) {
	proxyURL, err := t.Proxy(req)
	if err != nil {
		return nil, errors.Wrap(err, "proxy")
	}
	if proxyURL != nil {
		if err := checkPublicHost(req.Context(), req.URL.Hostname()); err != nil {
			return nil, err
		}
	}
	return t.Transport.RoundTrip(req) //nolint:wrapcheck
}

// fetchTarget gets target and returns its body. proxy, if not empty, is the
// proxy to use instead of those from the environment. If publicOnly, only
// public addresses can be reached, through every redirect.
func (a *apiImpl) fetchTarget(ctx context.Context, target string, proxy string, publicOnly bool) ([]byte, error) {
	targetURL, err := url.Parse(target)
	if err != nil || (targetURL.Scheme != "http" && targetURL.Scheme != "https") {
		return nil, ErrTargetScheme
	}

	transport := a.baseTransport.Clone()
	if proxy != "" {
		proxyURL, err := url.Parse(proxy)
		if err != nil {
			return nil, ErrProxyScheme
		}
		switch proxyURL.Scheme {
		case "http", "https", "socks5", "socks5h":
		default:
			return nil, ErrProxyScheme
		}
		transport.Proxy = http.ProxyURL(proxyURL)
	}
	defer transport.CloseIdleConnections()

	var roundTripper http.RoundTripper = transport
	if publicOnly {
		roundTripper = newGuardedTransport(transport)
	}

	client := resty.NewWithClient(&http.Client{Transport: roundTripper, Timeout: a.httpClient.GetClient().Timeout}) //nolint:exhaustruct
	client.Header = a.httpClient.Header.Clone()
	client.SetResponseBodyLimit(MaxResponseBytes)

	resp, err := client.NewRequest().SetContext(ctx).Get(target)
	if err != nil {
		return nil, errors.Wrap(err, "target request failed")
	}
	if !resp.IsSuccess() {
		return nil, fmt.Errorf("%w: %s", ErrTargetStatus, resp.Status())
	}
	return resp.Body(), nil
}
