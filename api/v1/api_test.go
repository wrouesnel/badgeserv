package api_test

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/http/httputil"
	"net/url"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/go-resty/resty/v2"
	"github.com/labstack/echo/v4"
	"github.com/wrouesnel/badgeserv/api/v1"
	"github.com/wrouesnel/badgeserv/pkg/badges"
	"github.com/wrouesnel/badgeserv/pkg/server/badgeconfig"
)

func newTestBadgeConfig() *badges.BadgeConfig {
	return &badges.BadgeConfig{
		FontSize:     11,
		XSpacing:     8,
		DefaultColor: "4c1",
		ColorList:    map[string]string{"green": "97CA00", "red": "e05d44"},
	}
}

func newTestServerBadgeService() badges.BadgeService {
	return badges.NewBadgeService(newTestBadgeConfig())
}

// newTestServer serves the API configured by cfg, with a badge service, HTTP
// client and empty predefined badges unless cfg has them.
func newTestServer(t *testing.T, cfg api.Config) *httptest.Server {
	t.Helper()
	if cfg.PredefinedBadges == nil {
		cfg.PredefinedBadges = &badgeconfig.Config{PredefinedBadges: map[string]badgeconfig.BadgeDefinition{}}
	}
	if cfg.BadgeService == nil {
		cfg.BadgeService = badges.NewBadgeService(newTestBadgeConfig())
	}
	if cfg.HTTPClient == nil {
		cfg.HTTPClient = resty.New()
	}
	apiInstance, _ := api.NewAPI(&cfg)
	e := echo.New()
	api.RegisterHandlersWithBaseURL(e, apiInstance, "/api/v1")
	srv := httptest.NewServer(e)
	t.Cleanup(srv.Close)
	return srv
}

// newJSONTarget serves body as JSON.
func newJSONTarget(t *testing.T, body string) *httptest.Server {
	t.Helper()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(body))
	}))
	t.Cleanup(srv.Close)
	return srv
}

// newCountingProxy is a forward HTTP proxy which counts the requests through it.
func newCountingProxy(t *testing.T) (*httptest.Server, *atomic.Int64) {
	t.Helper()
	count := &atomic.Int64{}
	proxy := &httputil.ReverseProxy{Rewrite: func(r *httputil.ProxyRequest) {
		count.Add(1)
		r.Out.URL = r.In.URL
		r.Out.Host = r.In.URL.Host
	}}
	srv := httptest.NewServer(proxy)
	t.Cleanup(srv.Close)
	return srv, count
}

func get(t *testing.T, rawURL string) (int, string, string) {
	t.Helper()
	resp, err := http.Get(rawURL) //nolint:noctx
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	var sb strings.Builder
	buf := make([]byte, 4096)
	for {
		n, rerr := resp.Body.Read(buf)
		sb.Write(buf[:n])
		if rerr != nil {
			break
		}
	}
	return resp.StatusCode, resp.Header.Get("Content-Type"), sb.String()
}

func TestStaticBadge(t *testing.T) {
	srv := newTestServer(t, api.Config{AllowRequestProxy: true, AllowPrivateTargets: true})
	qry := url.Values{"label": {"build"}, "message": {"{{ 2 + 3 }} ok"}, "color": {"green"}}
	status, contentType, body := get(t, srv.URL+"/api/v1/badge/static?"+qry.Encode())
	if status != http.StatusOK || contentType != "image/svg+xml" {
		t.Fatalf("got %d %s: %s", status, contentType, body)
	}
	for _, want := range []string{"<svg", "build", "5 ok", "#97CA00"} {
		if !strings.Contains(body, want) {
			t.Errorf("badge does not contain %q: %s", want, body)
		}
	}
}

func TestStaticBadgeInvalidTemplate(t *testing.T) {
	srv := newTestServer(t, api.Config{AllowRequestProxy: true, AllowPrivateTargets: true})
	status, _, body := get(t, srv.URL+"/api/v1/badge/static?"+url.Values{"message": {"{{ unclosed"}}.Encode())
	if status != http.StatusBadRequest || !strings.Contains(body, "Line 1 Col 4") {
		t.Fatalf("got status %d, want 400 with the error's position in the user's template: %s", status, body)
	}
}

func TestDynamicBadge(t *testing.T) {
	target := newJSONTarget(t, `{"build":{"status":"passing"},"failed":0}`)
	srv := newTestServer(t, api.Config{AllowRequestProxy: true, AllowPrivateTargets: true})
	qry := url.Values{
		"target":  {target.URL},
		"label":   {"ci"},
		"message": {"{{ r.build.status }}"},
		"color":   {"{% if r.failed > 0 %}red{% else %}green{% endif %}"},
	}
	status, _, body := get(t, srv.URL+"/api/v1/badge/dynamic?"+qry.Encode())
	if status != http.StatusOK {
		t.Fatalf("got %d: %s", status, body)
	}
	for _, want := range []string{"passing", "#97CA00"} {
		if !strings.Contains(body, want) {
			t.Errorf("badge does not contain %q: %s", want, body)
		}
	}
}

func TestDynamicBadgeProxy(t *testing.T) {
	target := newJSONTarget(t, `{"v":"proxied"}`)
	proxy, count := newCountingProxy(t)
	srv := newTestServer(t, api.Config{AllowRequestProxy: true, AllowPrivateTargets: true})

	qry := url.Values{"target": {target.URL}, "message": {"{{ r.v }}"}, "proxy": {proxy.URL}}
	status, _, body := get(t, srv.URL+"/api/v1/badge/dynamic?"+qry.Encode())
	if status != http.StatusOK || !strings.Contains(body, "proxied") {
		t.Fatalf("got %d: %s", status, body)
	}
	if count.Load() != 1 {
		t.Errorf("proxy saw %d requests, want 1", count.Load())
	}

	// Without a proxy parameter the request goes direct.
	qry.Del("proxy")
	if status, _, body := get(t, srv.URL+"/api/v1/badge/dynamic?"+qry.Encode()); status != http.StatusOK {
		t.Fatalf("got %d: %s", status, body)
	}
	if count.Load() != 1 {
		t.Errorf("proxy saw %d requests after a direct request, want 1", count.Load())
	}
}

func TestDynamicBadgeProxyRejected(t *testing.T) {
	target := newJSONTarget(t, `{}`)
	for name, tc := range map[string]struct {
		allow bool
		proxy string
	}{
		"bad scheme": {true, "ftp://proxy.example:21"},
		"disallowed": {false, "http://proxy.example:3128"},
	} {
		t.Run(name, func(t *testing.T) {
			srv := newTestServer(t, api.Config{AllowRequestProxy: tc.allow, AllowPrivateTargets: true})
			qry := url.Values{"target": {target.URL}, "proxy": {tc.proxy}}
			if status, _, body := get(t, srv.URL+"/api/v1/badge/dynamic?"+qry.Encode()); status != http.StatusBadRequest {
				t.Fatalf("got %d, want 400: %s", status, body)
			}
		})
	}
}

func TestPredefinedBadges(t *testing.T) {
	target := newJSONTarget(t, `{"title":"Widget"}`)
	proxy, count := newCountingProxy(t)
	predefined := &badgeconfig.Config{PredefinedBadges: map[string]badgeconfig.BadgeDefinition{
		"product": {
			BadgeDesc:   badgeconfig.BadgeDesc{Label: "{{ r.title }}", Message: "#{{ id }}", Color: "red"},
			Target:      target.URL + "/products/{{ id }}",
			Description: "A product",
			Parameters:  map[string]string{"id": "Product ID"},
			Examples: []badgeconfig.BadgeExample{
				{Description: "first", Parameters: map[string]string{"id": "1"}},
				{Description: "second", Parameters: map[string]string{"id": "2"}},
			},
		},
		"proxied": {
			BadgeDesc: badgeconfig.BadgeDesc{Message: "{{ r.title }}"},
			Target:    target.URL,
			Proxy:     proxy.URL,
		},
	}}
	// Request-specified proxies and private targets are disabled: the
	// configured proxy and target are still used.
	srv := newTestServer(t, api.Config{PredefinedBadges: predefined})

	status, _, body := get(t, srv.URL+"/api/v1/badge/predefined")
	if status != http.StatusOK {
		t.Fatalf("got %d: %s", status, body)
	}
	var list []api.PredefinedBadgeDesc
	if err := json.Unmarshal([]byte(body), &list); err != nil {
		t.Fatal(err)
	}
	if len(list) != 2 || list[0].Name != "product" || len(list[0].Examples) != 2 || list[0].Parameters[0].Name != "id" {
		t.Fatalf("unexpected predefined badge list: %s", body)
	}

	// Every example URL renders.
	for _, example := range list[0].Examples {
		status, _, body := get(t, srv.URL+"/api/v1/"+example.Url)
		if status != http.StatusOK || !strings.Contains(body, "Widget") {
			t.Fatalf("example %s: got %d: %s", example.Url, status, body)
		}
	}

	status, _, body = get(t, srv.URL+"/api/v1/badge/predefined/proxied")
	if status != http.StatusOK || !strings.Contains(body, "Widget") || count.Load() != 1 {
		t.Fatalf("proxied predefined badge: got %d (proxy requests %d): %s", status, count.Load(), body)
	}

	if status, _, _ := get(t, srv.URL+"/api/v1/badge/predefined/nonexistent"); status != http.StatusNotFound {
		t.Fatalf("got %d, want 404", status)
	}
}

func TestBadgeDefaultColor(t *testing.T) {
	srv := newTestServer(t, api.Config{AllowRequestProxy: true, AllowPrivateTargets: true})
	status, _, body := get(t, srv.URL+"/api/v1/badge/static?message=x")
	if status != http.StatusOK || !strings.Contains(body, "#4c1") {
		t.Fatalf("got %d, want the default color #4c1: %s", status, body)
	}
}

func TestDynamicBadgeEscapesOnce(t *testing.T) {
	target := newJSONTarget(t, `{"v":"R&D <team>"}`)
	srv := newTestServer(t, api.Config{AllowRequestProxy: true, AllowPrivateTargets: true})
	qry := url.Values{"target": {target.URL}, "message": {"{{ r.v }}"}}
	status, _, body := get(t, srv.URL+"/api/v1/badge/dynamic?"+qry.Encode())
	if status != http.StatusOK || !strings.Contains(body, "R&amp;D &lt;team&gt;") {
		t.Fatalf("got %d, want the value escaped once: %s", status, body)
	}
}

func TestPredefinedTargetNotEscaped(t *testing.T) {
	var gotQuery atomic.Value
	target := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotQuery.Store(r.URL.RawQuery)
		_, _ = w.Write([]byte(`{}`))
	}))
	t.Cleanup(target.Close)
	predefined := &badgeconfig.Config{PredefinedBadges: map[string]badgeconfig.BadgeDefinition{
		"q": {Target: target.URL + "/?a={{ a }}&b=1", Parameters: map[string]string{"a": "A"}},
	}}
	srv := newTestServer(t, api.Config{PredefinedBadges: predefined})
	// An apostrophe is HTML-escaped (&#39;) by pongo2's autoescaping.
	if status, _, body := get(t, srv.URL+"/api/v1/badge/predefined/q?"+url.Values{"a": {"it's"}}.Encode()); status != http.StatusOK {
		t.Fatalf("got %d: %s", status, body)
	}
	got, _ := gotQuery.Load().(string)
	if qry, err := url.ParseQuery(got); err != nil || qry.Get("a") != "it's" || qry.Get("b") != "1" {
		t.Fatalf("target got query %q, want a=it's and b=1", got)
	}
}
