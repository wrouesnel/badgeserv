package api_test

import (
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"reflect"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/labstack/echo/v4"
	"github.com/wrouesnel/badgeserv/api/v1"
	"github.com/wrouesnel/badgeserv/pkg/server/badgeconfig"
)

func staticBadge(t *testing.T, srv *httptest.Server, message string) (int, string) {
	t.Helper()
	status, _, body := get(t, srv.URL+"/api/v1/badge/static?"+url.Values{"message": {message}}.Encode())
	return status, body
}

func TestTemplatesCantReadFiles(t *testing.T) {
	srv := newTestServer(t, api.Config{})
	for _, tmpl := range []string{
		`{% ssi "/etc/hostname" %}`,
		`{% include "/etc/hostname" %}`,
		`{% import "/etc/hostname" m %}`,
		`{% extends "/etc/hostname" %}`,
	} {
		if status, body := staticBadge(t, srv, tmpl); status != http.StatusBadRequest || !strings.Contains(body, "banned") {
			t.Errorf("%s: got %d, want 400 banned: %s", tmpl, status, body)
		}
	}
}

func TestTemplatesCantMultiplyWork(t *testing.T) {
	srv := newTestServer(t, api.Config{})
	for _, tmpl := range []string{
		`{% for a in "aaaa" %}{% for b in "bbbb" %}x{% endfor %}{% endfor %}`,
		`{% macro m() %}{{ m() }}{% endmacro %}{{ m() }}`,
		`{% lorem 100000 w %}`,
		`{{ "x"|ljust:100000000 }}`,
		`{{ "x"|rjust:100000000 }}`,
		`{{ "x"|center:100000000 }}`,
		`{{ 1|stringformat:"%100000000d" }}`,
	} {
		if status, body := staticBadge(t, srv, tmpl); status != http.StatusBadRequest || !strings.Contains(body, "banned") {
			t.Errorf("%s: got %d, want 400 banned: %s", tmpl, status, body)
		}
	}
}

func TestFloatformatLimited(t *testing.T) {
	srv := newTestServer(t, api.Config{})
	for tmpl, want := range map[string]string{
		`{{ 87.456|floatformat:1 }}`:    "87.5",
		`{{ 87.456|floatformat }}`:      "87.5",
		`{{ 87.0|floatformat }}`:        "87",
		`{{ 87.0|floatformat:"-2" }}`:   "87",
		`{{ 87.456|floatformat:"-2" }}`: "87.46",
		`{{ 1.5|floatformat:20 }}`:      "1.50000000000000000000",
	} {
		if status, body := staticBadge(t, srv, tmpl); status != http.StatusOK || !strings.Contains(body, ">"+want+"<") {
			t.Errorf("%s: got %d, want %q: %s", tmpl, status, want, body)
		}
	}
	if status, body := staticBadge(t, srv, `{{ 1.5|floatformat:100000000 }}`); status != http.StatusBadRequest || !strings.Contains(body, "decimal places") {
		t.Errorf("got %d, want 400: %s", status, body)
	}
}

func TestTemplateLengthLimits(t *testing.T) {
	srv := newTestServer(t, api.Config{AllowPrivateTargets: true})
	if status, body := staticBadge(t, srv, strings.Repeat("x", api.MaxTemplateLength+1)); status != http.StatusBadRequest || !strings.Contains(body, "longer than") {
		t.Errorf("long template: got %d: %s", status, body)
	}
	if status, _ := staticBadge(t, srv, strings.Repeat("x", api.MaxTemplateLength)); status != http.StatusOK {
		t.Errorf("template of the maximum length: got %d", status)
	}

	target := newJSONTarget(t, fmt.Sprintf(`{"long": %q}`, strings.Repeat("y", api.MaxRenderedLength+1)))
	qry := url.Values{"target": {target.URL}, "message": {"{{ r.long }}"}}
	if status, _, body := get(t, srv.URL+"/api/v1/badge/dynamic?"+qry.Encode()); status != http.StatusBadRequest || !strings.Contains(body, "rendered template is longer") {
		t.Errorf("long result: got %d: %s", status, body)
	}
}

func TestTemplateExecutionError(t *testing.T) {
	srv := newTestServer(t, api.Config{})
	if status, body := staticBadge(t, srv, `{{ "a"|slice:"x" }}`); status != http.StatusBadRequest || !strings.Contains(body, "execution failed") {
		t.Errorf("got %d: %s", status, body)
	}
}

// newFakeProxy is a forward HTTP proxy which answers every request itself:
// with a redirect to redirectTo for the path /redirect, otherwise with body.
func newFakeProxy(t *testing.T, body string, redirectTo string) (*httptest.Server, *atomic.Int64) {
	t.Helper()
	count := &atomic.Int64{}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		count.Add(1)
		if r.URL.Path == "/redirect" {
			http.Redirect(w, r, redirectTo, http.StatusFound)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(body))
	}))
	t.Cleanup(srv.Close)
	return srv, count
}

func dynamicBadge(t *testing.T, srv *httptest.Server, qry url.Values) (int, string) {
	t.Helper()
	status, _, body := get(t, srv.URL+"/api/v1/badge/dynamic?"+qry.Encode())
	return status, body
}

func TestDynamicTargetsMustBePublic(t *testing.T) {
	target := newJSONTarget(t, `{"secret":"internal-only"}`)
	srv := newTestServer(t, api.Config{AllowRequestProxy: true})

	// A loopback target is refused when it's dialed.
	if status, body := dynamicBadge(t, srv, url.Values{"target": {target.URL}, "message": {"{{ r.secret }}"}}); status != http.StatusBadGateway || !strings.Contains(body, "not allowed") || strings.Contains(body, "internal-only") {
		t.Errorf("loopback target: got %d: %s", status, body)
	}

	// Through a proxy, which may be private, a public target is fetched.
	proxy, count := newFakeProxy(t, `{"v":"public"}`, "http://127.0.0.1:1/")
	publicTarget := "http://203.0.113.10/status"
	if status, body := dynamicBadge(t, srv, url.Values{"target": {publicTarget}, "proxy": {proxy.URL}, "message": {"{{ r.v }}"}}); status != http.StatusOK || !strings.Contains(body, "public") {
		t.Errorf("public target through a proxy: got %d: %s", status, body)
	}
	if count.Load() != 1 {
		t.Errorf("proxy saw %d requests, want 1", count.Load())
	}

	// But a private one isn't, nor is a redirect to one.
	for _, target := range []string{"http://127.0.0.1/", "http://10.1.2.3/", "http://[::1]/", publicTarget[:len(publicTarget)-len("/status")] + "/redirect"} {
		if status, body := dynamicBadge(t, srv, url.Values{"target": {target}, "proxy": {proxy.URL}}); status != http.StatusBadGateway || !strings.Contains(body, "not allowed") {
			t.Errorf("%s through a proxy: got %d: %s", target, status, body)
		}
	}
	if count.Load() != 2 {
		t.Errorf("proxy saw %d requests, want 2: only the redirect's first hop", count.Load())
	}

	// A target which can't be resolved can't be checked.
	if status, body := dynamicBadge(t, srv, url.Values{"target": {"http://bad..name/"}, "proxy": {proxy.URL}}); status != http.StatusBadGateway || !strings.Contains(body, "resolving target") {
		t.Errorf("unresolvable target: got %d: %s", status, body)
	}

	// A proxy without a port is dialed on its scheme's default port.
	if status, body := dynamicBadge(t, srv, url.Values{"target": {publicTarget}, "proxy": {"socks5://127.0.0.1"}}); status != http.StatusBadGateway || !strings.Contains(body, "127.0.0.1:1080") {
		t.Errorf("proxy without a port: got %d: %s", status, body)
	}
}

func TestDynamicTargetErrors(t *testing.T) {
	failing := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/large":
			_, _ = w.Write([]byte(`{"v":"` + strings.Repeat("x", api.MaxResponseBytes) + `"}`))
		case "/invalid":
			_, _ = w.Write([]byte(`not json`))
		default:
			w.WriteHeader(http.StatusInternalServerError)
			_, _ = w.Write([]byte(`{"status":"broken"}`))
		}
	}))
	t.Cleanup(failing.Close)
	srv := newTestServer(t, api.Config{AllowPrivateTargets: true, AllowRequestProxy: true})

	for name, tc := range map[string]struct {
		qry    url.Values
		status int
		want   string
	}{
		"error status":     {url.Values{"target": {failing.URL + "/error"}}, http.StatusBadGateway, "500 Internal Server Error"},
		"too large":        {url.Values{"target": {failing.URL + "/large"}}, http.StatusBadGateway, "too large"},
		"invalid JSON":     {url.Values{"target": {failing.URL + "/invalid"}}, http.StatusBadGateway, "DecodeTargetResponse"},
		"unreachable":      {url.Values{"target": {"http://127.0.0.1:1/"}}, http.StatusBadGateway, "connection refused"},
		"file target":      {url.Values{"target": {"file:///etc/passwd"}}, http.StatusBadRequest, "http or https URL"},
		"unparsable":       {url.Values{"target": {"://x"}}, http.StatusBadRequest, "http or https URL"},
		"unparsable proxy": {url.Values{"target": {failing.URL}, "proxy": {"http://[::1"}}, http.StatusBadRequest, "proxy must be"},
	} {
		t.Run(name, func(t *testing.T) {
			if status, body := dynamicBadge(t, srv, tc.qry); status != tc.status || !strings.Contains(body, tc.want) {
				t.Errorf("got %d, want %d with %q: %s", status, tc.status, tc.want, body)
			}
		})
	}
}

func TestPredefinedBadgeHidesTarget(t *testing.T) {
	var gotPath, gotQuery atomic.Value
	target := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotPath.Store(r.URL.EscapedPath())
		gotQuery.Store(r.URL.RawQuery)
		if strings.HasSuffix(r.URL.Path, "/fail") {
			w.WriteHeader(http.StatusForbidden)
		}
		_, _ = w.Write([]byte(`{"v":"ok"}`))
	}))
	t.Cleanup(target.Close)
	predefined := &badgeconfig.Config{PredefinedBadges: map[string]badgeconfig.BadgeDefinition{
		"secret": {
			BadgeDesc:  badgeconfig.BadgeDesc{Message: "{{ r.v }}"},
			Target:     target.URL + "/api/{{ id }}?access_token=SUPERSECRET",
			Parameters: map[string]string{"id": "item"},
		},
		"broken": {Target: "{% if %}"},
	}}
	srv := newTestServer(t, api.Config{PredefinedBadges: predefined})

	// Parameters can't change the target beyond their place in it.
	status, _, body := get(t, srv.URL+"/api/v1/badge/predefined/secret?"+url.Values{"id": {"../other?x=1#\n"}}.Encode())
	if status != http.StatusOK {
		t.Fatalf("got %d: %s", status, body)
	}
	if path, _ := gotPath.Load().(string); path != "/api/..%2Fother%3Fx%3D1%23%0A" {
		t.Errorf("target got path %q", path)
	}
	if query, _ := gotQuery.Load().(string); query != "access_token=SUPERSECRET" {
		t.Errorf("target got query %q", query)
	}

	// Errors don't show the target.
	for name, path := range map[string]string{
		"failing target":   "secret?id=fail",
		"long parameter":   "secret?id=" + strings.Repeat("x", api.MaxRenderedLength),
		"invalid template": "broken",
	} {
		status, _, body := get(t, srv.URL+"/api/v1/badge/predefined/"+path)
		if status < 400 || strings.Contains(body, "SUPERSECRET") || strings.Contains(body, target.URL) || strings.Contains(body, "{% if") {
			t.Errorf("%s: got %d, which shows the target: %s", name, status, body)
		}
	}
}

func TestPredefinedExampleURLs(t *testing.T) {
	target := newJSONTarget(t, `{}`)
	predefined := &badgeconfig.Config{PredefinedBadges: map[string]badgeconfig.BadgeDefinition{
		"a b/c": {
			BadgeDesc:  badgeconfig.BadgeDesc{Message: "ok"},
			Target:     target.URL,
			Parameters: map[string]string{"p": "a parameter"},
			Examples: []badgeconfig.BadgeExample{
				{Description: "with", Parameters: map[string]string{"p": "x y"}},
				{Description: "without"},
			},
		},
	}}
	list := api.PredefinedBadgeList(predefined)
	if len(list) != 1 || len(list[0].Examples) != 2 {
		t.Fatalf("got %+v", list)
	}
	if got := list[0].Examples[0].Url; got != "badge/predefined/a%20b%2Fc?p=x+y" {
		t.Errorf("got %q", got)
	}
	if got := list[0].Examples[1].Url; got != "badge/predefined/a%20b%2Fc" {
		t.Errorf("got %q", got)
	}
	if len(api.PredefinedBadgeList(nil)) != 0 {
		t.Error("no configuration should list no badges")
	}

	srv := newTestServer(t, api.Config{PredefinedBadges: predefined})
	for _, example := range list[0].Examples {
		if status, _, body := get(t, srv.URL+"/api/v1/"+example.Url); status != http.StatusOK {
			t.Errorf("%s: got %d: %s", example.Url, status, body)
		}
	}
}

func TestBadgeETag(t *testing.T) {
	srv := newTestServer(t, api.Config{})
	badgeURL := srv.URL + "/api/v1/badge/static?message=x"
	resp, err := http.Get(badgeURL) //nolint:noctx
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	etag := resp.Header.Get("ETag")
	if !strings.HasPrefix(etag, `"sha256-`) {
		t.Fatalf("got ETag %q", etag)
	}

	for ifNoneMatch, want := range map[string]int{
		etag:               http.StatusNotModified,
		"W/" + etag:        http.StatusNotModified,
		`"other", ` + etag: http.StatusNotModified,
		"*":                http.StatusNotModified,
		`"other"`:          http.StatusOK,
		"":                 http.StatusOK,
	} {
		req, _ := http.NewRequest(http.MethodGet, badgeURL, nil) //nolint:noctx
		if ifNoneMatch != "" {
			req.Header.Set("If-None-Match", ifNoneMatch)
		}
		resp, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		resp.Body.Close()
		if resp.StatusCode != want {
			t.Errorf("If-None-Match %q: got %d, want %d", ifNoneMatch, resp.StatusCode, want)
		}
	}
}

func TestParameterBinding(t *testing.T) {
	srv := newTestServer(t, api.Config{})
	for _, query := range []string{
		"badge/dynamic?label=x",
		"badge/dynamic?target=a&target=b",
		"badge/dynamic?target=a&proxy=a&proxy=b",
		"badge/dynamic?target=a&label=a&label=b",
		"badge/dynamic?target=a&message=a&message=b",
		"badge/dynamic?target=a&color=a&color=b",
		"badge/static?label=a&label=b",
		"badge/static?message=a&message=b",
		"badge/static?color=a&color=b",
	} {
		if status, _, body := get(t, srv.URL+"/api/v1/"+query); status != http.StatusBadRequest {
			t.Errorf("%s: got %d, want 400: %s", query, status, body)
		}
	}
}

func TestPredefinedNameBinding(t *testing.T) {
	apiInstance, _ := api.NewAPI(&api.Config{
		BadgeService:     newTestServerBadgeService(),
		PredefinedBadges: &badgeconfig.Config{},
	})
	e := echo.New()
	api.RegisterHandlersWithBaseURL(e, apiInstance, "/api/v1")
	// Go's server rejects such a path, but one could arrive behind a proxy.
	req := httptest.NewRequest(http.MethodGet, "/api/v1/badge/predefined/x", nil)
	req.URL.RawPath = "/api/v1/badge/predefined/%zz"
	rec := httptest.NewRecorder()
	e.ServeHTTP(rec, req)
	if rec.Code != http.StatusBadRequest {
		t.Errorf("got %d, want 400: %s", rec.Code, rec.Body.String())
	}
}

func TestPingAndSpec(t *testing.T) {
	srv := newTestServer(t, api.Config{})
	if status, contentType, body := get(t, srv.URL+"/api/v1/ping"); status != http.StatusOK || contentType != "application/json" || !strings.Contains(body, `"status":"ok"`) {
		t.Errorf("ping: got %d %s: %s", status, contentType, body)
	}
	if status, _, body := get(t, srv.URL+"/api/v1/openapi.yaml"); status != http.StatusOK || !strings.Contains(body, "openapi:") {
		t.Errorf("spec: got %d: %.100s", status, body)
	}
	if !api.Ok.Valid() || api.PingResponseStatus("down").Valid() {
		t.Error("PingResponseStatus.Valid is wrong")
	}
}

func TestDecodeTargetResponse(t *testing.T) {
	decoded, err := api.DecodeTargetResponse([]byte(`{"n": 120, "f": 87.5, "big": 1e20, "neg": -3, "list": [1, 2.5, {"x": 4}], "s": "5", "b": true, "z": null}`))
	if err != nil {
		t.Fatal(err)
	}
	want := map[string]interface{}{
		"n": int64(120), "f": 87.5, "big": 1e20, "neg": int64(-3),
		"list": []interface{}{int64(1), 2.5, map[string]interface{}{"x": int64(4)}},
		"s":    "5", "b": true, "z": nil,
	}
	if !reflect.DeepEqual(decoded, want) {
		t.Errorf("got %#v, want %#v", decoded, want)
	}
	if _, err := api.DecodeTargetResponse([]byte(`{`)); err == nil {
		t.Error("expected an error for invalid JSON")
	}
}

func TestPredefinedBadgeListSorted(t *testing.T) {
	list := api.PredefinedBadgeList(&badgeconfig.Config{PredefinedBadges: map[string]badgeconfig.BadgeDefinition{
		"zeta":  {Parameters: map[string]string{"b": "B", "a": "A", "c": "C"}},
		"alpha": {},
		"mid":   {},
	}})
	var names []string
	for _, badge := range list {
		names = append(names, badge.Name)
	}
	if strings.Join(names, ",") != "alpha,mid,zeta" {
		t.Errorf("badges in order %v", names)
	}
	params := list[2].Parameters
	if len(params) != 3 || params[0].Name != "a" || params[1].Name != "b" || params[2].Name != "c" || params[0].Description != "A" {
		t.Errorf("parameters %+v", params)
	}
}
