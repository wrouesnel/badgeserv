package api

import (
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"net/url"
	"strings"
	"testing"

	"github.com/go-resty/resty/v2"
	"github.com/labstack/echo/v4"
	"github.com/tdewolff/minify/v2"
	"github.com/wrouesnel/badgeserv/pkg/badges"
	"github.com/wrouesnel/badgeserv/pkg/server/badgeconfig"
)

func TestIsPublicAddr(t *testing.T) {
	for addr, want := range map[string]bool{
		"8.8.8.8":          true,
		"203.0.113.10":     true,
		"2001:4860::8888":  true,
		"127.0.0.1":        false,
		"10.1.2.3":         false,
		"172.16.0.1":       false,
		"192.168.1.1":      false,
		"100.64.1.1":       false,
		"169.254.169.254":  false,
		"0.0.0.0":          false,
		"224.0.0.1":        false,
		"255.255.255.255":  false,
		"::1":              false,
		"::":               false,
		"fc00::1":          false,
		"fe80::1":          false,
		"::ffff:127.0.0.1": false,
		"::ffff:8.8.8.8":   true,
	} {
		if got := isPublicAddr(netip.MustParseAddr(addr)); got != want {
			t.Errorf("isPublicAddr(%s) = %v, want %v", addr, got, want)
		}
	}
}

func TestPublicOnlyControl(t *testing.T) {
	for address, wantErr := range map[string]bool{
		"8.8.8.8:80":   false,
		"[::1]:80":     true,
		"10.0.0.1:443": true,
		"not-an-addr":  true,
	} {
		if err := publicOnlyControl("tcp", address, nil); (err != nil) != wantErr {
			t.Errorf("%s: got %v", address, err)
		}
	}
}

func TestProxyAddr(t *testing.T) {
	for proxy, want := range map[string]string{
		"http://p":             "p:80",
		"https://p":            "p:443",
		"socks5://p":           "p:1080",
		"socks5h://p":          "p:1080",
		"http://p:3128":        "p:3128",
		"http://[2001:db8::1]": "[2001:db8::1]:80",
	} {
		if got := proxyAddr(&url.URL{Scheme: strings.SplitN(proxy, ":", 2)[0], Host: strings.SplitN(proxy, "//", 2)[1]}); got != want {
			t.Errorf("%s: got %s, want %s", proxy, got, want)
		}
	}
}

func newTestAPI(t *testing.T, badgeService badges.BadgeService) *apiImpl {
	t.Helper()
	apiInstance, _ := NewAPI(&Config{
		BadgeService:     badgeService,
		HTTPClient:       resty.New(),
		PredefinedBadges: &badgeconfig.Config{},
	})
	impl, ok := apiInstance.(*apiImpl)
	if !ok {
		t.Fatalf("NewAPI returned %T", apiInstance)
	}
	return impl
}

func serve(impl *apiImpl, target string) *httptest.ResponseRecorder {
	e := echo.New()
	RegisterHandlers(e, impl)
	rec := httptest.NewRecorder()
	e.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, target, nil))
	return rec
}

func TestNewAPIRequiresBadgeService(t *testing.T) {
	if apiInstance, prefix := NewAPI(&Config{}); apiInstance != nil || prefix != "err" {
		t.Errorf("got %v, %q", apiInstance, prefix)
	}
}

type failingBadgeService struct{ badges.BadgeService }

func (failingBadgeService) CreateBadge(badges.BadgeDesc) (string, error) {
	return "", errors.New("no badge")
}

func TestBadgeCreationFailure(t *testing.T) {
	rec := serve(newTestAPI(t, failingBadgeService{}), "/badge/static?message=x")
	if rec.Code != http.StatusInternalServerError || !strings.Contains(rec.Body.String(), "no badge") {
		t.Errorf("got %d: %s", rec.Code, rec.Body.String())
	}
}

func TestMinificationFailure(t *testing.T) {
	impl := newTestAPI(t, badges.NewBadgeService(&badges.BadgeConfig{FontSize: 11, XSpacing: 8, DefaultColor: "4c1"}))
	impl.minify = minify.New()
	impl.minify.AddFunc("image/svg+xml", func(*minify.M, io.Writer, io.Reader, map[string]string) error {
		return errors.New("no minifying")
	})
	rec := serve(impl, "/badge/static?message=x")
	if rec.Code != http.StatusInternalServerError || !strings.Contains(rec.Body.String(), "no minifying") {
		t.Errorf("got %d: %s", rec.Code, rec.Body.String())
	}
}

func TestEnvironmentProxyError(t *testing.T) {
	impl := newTestAPI(t, badges.NewBadgeService(&badges.BadgeConfig{FontSize: 11, XSpacing: 8, DefaultColor: "4c1"}))
	impl.baseTransport.Proxy = func(*http.Request) (*url.URL, error) { return nil, errors.New("bad proxy environment") }
	rec := serve(impl, "/badge/dynamic?target=http://203.0.113.10/")
	if rec.Code != http.StatusBadGateway || !strings.Contains(rec.Body.String(), "bad proxy environment") {
		t.Errorf("got %d: %s", rec.Code, rec.Body.String())
	}
}

func TestUserTemplatesCantLoadFiles(t *testing.T) {
	// pongo2 doesn't wrap the loader's error.
	if _, err := userTemplates.FromFile("/etc/hostname"); err == nil || !strings.Contains(err.Error(), "unable to resolve template") {
		t.Errorf("got %v, want an error", err)
	}
}
