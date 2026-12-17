package server

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/flosch/pongo2/v6"
	"github.com/labstack/echo/v4"
	"github.com/samber/lo"
	"github.com/wrouesnel/badgeserv/api/v1"
	"github.com/wrouesnel/badgeserv/assets"
	"github.com/wrouesnel/badgeserv/pkg/badges"
)

func testBadgeConfig() badges.BadgeConfig {
	return badges.BadgeConfig{FontSize: 11, XSpacing: 8, DefaultColor: "4c1", ColorList: map[string]string{"red": "e05d44"}}
}

func request(t *testing.T, handler http.Handler, method string, path string) *httptest.ResponseRecorder {
	t.Helper()
	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, httptest.NewRequest(method, path, nil))
	return rec
}

func newTestEcho(t *testing.T, prefix string) *echo.Echo {
	t.Helper()
	badgeConfig := testBadgeConfig()
	badgeService := badges.NewBadgeService(&badgeConfig)
	apiInstance, apiPrefix := api.NewAPI(&api.Config{BadgeService: badgeService})
	globals := pongo2.Context{
		"ApiBasePath":       apiBasePath(prefix, apiPrefix),
		"AllowRequestProxy": prefix != "",
		"Version":           map[string]string{"Version": "1.2.3", "Name": "badgeserv", "Description": "Badge server"},
		"Colors":            badgeService.Colors,
		"PongoHelp":         lo.Must(NewPongoHelp()),
		"PredefinedBadges":  []api.PredefinedBadgeDesc{{Name: "listed-badge", Examples: []api.PredefinedBadgeExample{{Url: "badge/predefined/listed-badge"}}}},
	}
	return NewEcho(assets.Config{}, globals, APIConfigure(APIServerConfig{Prefix: prefix}, apiInstance, apiPrefix))
}

func TestIndex(t *testing.T) {
	rec := request(t, newTestEcho(t, "/prefix"), http.MethodGet, "/")
	body := rec.Body.String()
	if rec.Code != http.StatusOK || !strings.HasPrefix(rec.Header().Get("Content-Type"), "text/html") {
		t.Fatalf("got %d %s", rec.Code, rec.Header().Get("Content-Type"))
	}
	for _, want := range []string{
		"1.2.3", "listed-badge", `data-api-base="/prefix/api/v1"`, `src="/prefix/api/v1/badge/predefined/listed-badge"`,
		`src="/prefix/api/v1/badge/static?message=red&color=red"`, "pongo2-help", "floatformat",
	} {
		if !strings.Contains(body, want) {
			t.Errorf("index doesn't contain %q", want)
		}
	}
	if strings.Contains(body, `"/api/v1`) {
		t.Error("index has an API path without the prefix")
	}
	if !strings.Contains(body, `id="dynamic-proxy"`) {
		t.Error("index has no proxy input with request proxies allowed")
	}
	if body := request(t, newTestEcho(t, ""), http.MethodGet, "/").Body.String(); strings.Contains(body, `id="dynamic-proxy"`) {
		t.Error("index has a proxy input with request proxies refused")
	}
}

func TestStatic(t *testing.T) {
	e := newTestEcho(t, "")
	css := lo.Must(assets.ReadFile("web/css/bootstrap.min.css"))

	rec := request(t, e, http.MethodGet, "/css/bootstrap.min.css")
	if rec.Code != http.StatusOK || rec.Header().Get("Content-Type") != "text/css" || rec.Body.Len() != len(css) {
		t.Errorf("GET css: got %d %s, %d bytes", rec.Code, rec.Header().Get("Content-Type"), rec.Body.Len())
	}
	rec = request(t, e, http.MethodGet, "/js/badgeserv.js")
	if rec.Code != http.StatusOK || rec.Header().Get("Content-Type") != "application/javascript" {
		t.Errorf("GET js: got %d %s", rec.Code, rec.Header().Get("Content-Type"))
	}

	// HEAD gets the headers, without the body, over a real connection.
	srv := httptest.NewServer(e)
	t.Cleanup(srv.Close)
	resp, err := http.Head(srv.URL + "/css/bootstrap.min.css") //nolint:noctx
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	if resp.StatusCode != http.StatusOK || resp.ContentLength != int64(len(css)) {
		t.Errorf("HEAD css: got %d, length %d", resp.StatusCode, resp.ContentLength)
	}

	for _, path := range []string{"/css/missing.css", "/css/", "/css/../index.html.p2", "/js/%2e%2e/index.html.p2"} {
		if rec := request(t, e, http.MethodGet, path); rec.Code != http.StatusNotFound {
			t.Errorf("%s: got %d, want 404", path, rec.Code)
		}
	}
}

func TestHealthAndMetrics(t *testing.T) {
	e := newTestEcho(t, "")
	for _, path := range []string{"/-/ready", "/-/live", "/-/started"} {
		rec := request(t, e, http.MethodGet, path)
		var resp struct {
			RespondedAt time.Time `json:"responded_at"`
		}
		if rec.Code != http.StatusOK || json.Unmarshal(rec.Body.Bytes(), &resp) != nil || time.Since(resp.RespondedAt) > time.Minute {
			t.Errorf("%s: got %d: %s", path, rec.Code, rec.Body.String())
		}
		if rec.Header().Get("Cache-Control") != "no-cache" {
			t.Errorf("%s: cacheable", path)
		}
	}

	request(t, e, http.MethodGet, "/api/v1/badge/static?message=x")
	body := request(t, e, http.MethodGet, "/metrics").Body.String()
	for _, want := range []string{"badgeserv_requests_total", `url="/api/v1/badge/static"`, "go_goroutines", "process_"} {
		if !strings.Contains(body, want) {
			t.Errorf("metrics don't contain %q", want)
		}
	}

	// Each server has its own metrics, so there can be more than one.
	if body := request(t, newTestEcho(t, ""), http.MethodGet, "/metrics").Body.String(); strings.Contains(body, `url="/api/v1/badge/static"`) {
		t.Error("a new server has another's metrics")
	}
}

func TestSwaggerUI(t *testing.T) {
	e := newTestEcho(t, "/p")
	rec := request(t, e, http.MethodGet, "/p/api/v1/ui")
	if rec.Code != http.StatusMovedPermanently || rec.Header().Get("Location") != "/p/api/v1/ui/" {
		t.Errorf("ui: got %d to %q", rec.Code, rec.Header().Get("Location"))
	}
	rec = request(t, e, http.MethodGet, "/p/api/v1/ui/")
	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), "swagger") {
		t.Errorf("ui/: got %d", rec.Code)
	}
	if rec := request(t, e, http.MethodGet, "/p/api/v1/ui/swagger_spec"); rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), "openapi") {
		t.Errorf("spec: got %d: %.100s", rec.Code, rec.Body.String())
	}
}

// captureListen replaces listen, for the test, with one which sends each
// listener's address to the returned channel.
func captureListen(t *testing.T) <-chan string {
	t.Helper()
	addrs := make(chan string, 1)
	listen = func(network, address string) (net.Listener, error) {
		listener, err := net.Listen(network, address)
		if err == nil {
			addrs <- listener.Addr().String()
		}
		return listener, err
	}
	t.Cleanup(func() { listen = net.Listen })
	return addrs
}

func get(t *testing.T, url string) (int, string) {
	t.Helper()
	resp, err := http.Get(url) //nolint:noctx
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	body, _ := io.ReadAll(resp.Body)
	return resp.StatusCode, string(body)
}

func TestServeLifecycle(t *testing.T) {
	addrs := captureListen(t)
	ctx, cancel := context.WithCancel(context.Background())
	served := make(chan error, 1)
	go func() { served <- Serve(ctx, newTestEcho(t, ""), "127.0.0.1:0") }()

	addr := <-addrs
	if status, _ := get(t, "http://"+addr+"/-/live"); status != http.StatusOK {
		t.Errorf("got %d", status)
	}
	cancel()
	if err := <-served; err != nil {
		t.Errorf("Serve returned %v", err)
	}
	if _, err := net.Dial("tcp", addr); err == nil {
		t.Error("still listening after shutdown")
	}
}

func TestServeListenError(t *testing.T) {
	listener := lo.Must(net.Listen("tcp", "127.0.0.1:0"))
	t.Cleanup(func() { listener.Close() })
	if err := Serve(context.Background(), newTestEcho(t, ""), listener.Addr().String()); err == nil {
		t.Error("expected an error for an address in use")
	}
}

func TestServeAcceptError(t *testing.T) {
	listen = func(network, address string) (net.Listener, error) {
		listener, err := net.Listen(network, address)
		if err == nil {
			listener.Close()
		}
		return listener, err
	}
	t.Cleanup(func() { listen = net.Listen })
	if err := Serve(context.Background(), newTestEcho(t, ""), "127.0.0.1:0"); err == nil {
		t.Error("expected an error from a failing listener")
	}
}

func TestServeShutdownTimeout(t *testing.T) {
	addrs := captureListen(t)
	shutdownTimeout = 50 * time.Millisecond
	t.Cleanup(func() { shutdownTimeout = 10 * time.Second })

	e := newTestEcho(t, "")
	release := make(chan struct{})
	started := make(chan struct{})
	e.GET("/slow", func(c echo.Context) error {
		close(started)
		<-release
		return c.NoContent(http.StatusOK)
	})
	ctx, cancel := context.WithCancel(context.Background())
	served := make(chan error, 1)
	go func() { served <- Serve(ctx, e, "127.0.0.1:0") }()

	addr := <-addrs
	go func() {
		if resp, err := http.Get("http://" + addr + "/slow"); err == nil { //nolint:noctx
			resp.Body.Close()
		}
	}()
	<-started
	cancel()
	if err := <-served; !errors.Is(err, context.DeadlineExceeded) {
		t.Errorf("got %v, want the shutdown to time out", err)
	}
	close(release)
}

func TestAPI(t *testing.T) {
	var gotUserAgent string
	target := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotUserAgent = r.UserAgent()
		_, _ = w.Write([]byte(`{"v": "from target"}`))
	}))
	t.Cleanup(target.Close)

	badgeDir := t.TempDir()
	lo.Must0(os.WriteFile(filepath.Join(badgeDir, "b.yml"), []byte(`predefined_badges:
  target:
    target: `+target.URL+`
    message: "{{ r.v }}"
`), 0o600))

	for _, userAgent := range []string{"", "custom/1.0"} {
		addrs := captureListen(t)
		ctx, cancel := context.WithCancel(context.Background())
		served := make(chan error, 1)
		serverConfig := APIServerConfig{Host: "127.0.0.1", Port: 0, Prefix: "/p"}
		serverConfig.HTTPClient.Timeout = 3 * time.Second
		serverConfig.HTTPClient.UserAgent = userAgent
		go func() { served <- API(ctx, serverConfig, testBadgeConfig(), assets.Config{}, badgeDir) }()

		base := "http://" + <-addrs
		if status, body := get(t, base+"/p/api/v1/badge/predefined/target"); status != http.StatusOK || !strings.Contains(body, "from target") {
			t.Errorf("predefined badge: got %d: %s", status, body)
		}
		if userAgent == "" && !strings.HasPrefix(gotUserAgent, "badgeserv/") || userAgent != "" && gotUserAgent != userAgent {
			t.Errorf("user agent %q, configured %q", gotUserAgent, userAgent)
		}
		// Private dynamic targets are refused by default.
		if status, body := get(t, base+"/p/api/v1/badge/dynamic?target="+target.URL); status != http.StatusBadGateway {
			t.Errorf("private dynamic target: got %d: %s", status, body)
		}
		if status, body := get(t, base+"/"); status != http.StatusOK || !strings.Contains(body, `data-api-base="/p/api/v1"`) {
			t.Errorf("index: got %d", status)
		}
		cancel()
		if err := <-served; err != nil {
			t.Errorf("API returned %v", err)
		}
	}
}

func TestAPIWithoutPredefinedBadges(t *testing.T) {
	addrs := captureListen(t)
	ctx, cancel := context.WithCancel(context.Background())
	served := make(chan error, 1)
	go func() { served <- API(ctx, APIServerConfig{Host: "127.0.0.1"}, testBadgeConfig(), assets.Config{}, "") }()
	base := "http://" + <-addrs
	if status, body := get(t, base+"/api/v1/badge/predefined"); status != http.StatusOK || body != "[]\n" {
		t.Errorf("got %d: %q", status, body)
	}
	cancel()
	if err := <-served; err != nil {
		t.Errorf("API returned %v", err)
	}
}

func TestAPIBadBadgeConfig(t *testing.T) {
	if err := API(context.Background(), APIServerConfig{}, testBadgeConfig(), assets.Config{}, filepath.Join(t.TempDir(), "missing")); err == nil {
		t.Error("expected an error for a missing badge directory")
	}
}
