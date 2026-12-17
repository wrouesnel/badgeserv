package pongorenderer_test

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"testing/fstest"

	"github.com/flosch/pongo2/v6"
	"github.com/labstack/echo/v4"
	"github.com/wrouesnel/badgeserv/pkg/pongorenderer"
)

func newEcho() *echo.Echo {
	set := pongo2.NewSet("test", pongo2.NewFSLoader(fstest.MapFS{
		"page.p2":   {Data: []byte("<p>{{ t.name }} {{ global }}</p>")},
		"broken.p2": {Data: []byte(`{{ t.name|slice:"x" }}`)},
	}))
	set.Globals = pongo2.Context{"global": "G"}
	e := echo.New()
	e.Renderer = pongorenderer.NewRenderer(set)
	for _, name := range []string{"page.p2", "broken.p2", "missing.p2"} {
		e.GET("/"+name, func(c echo.Context) error {
			return c.Render(http.StatusTeapot, name, map[string]string{"name": "N"})
		})
	}
	return e
}

func request(e *echo.Echo, path string) *httptest.ResponseRecorder {
	rec := httptest.NewRecorder()
	e.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, path, nil))
	return rec
}

func TestRender(t *testing.T) {
	rec := request(newEcho(), "/page.p2")
	// The page goes through echo, so it gets the handler's status and an HTML type.
	if rec.Code != http.StatusTeapot || rec.Body.String() != "<p>N G</p>" || !strings.HasPrefix(rec.Header().Get("Content-Type"), "text/html") {
		t.Errorf("got %d %s: %q", rec.Code, rec.Header().Get("Content-Type"), rec.Body.String())
	}
}

func TestRenderErrors(t *testing.T) {
	for _, path := range []string{"/missing.p2", "/broken.p2"} {
		rec := request(newEcho(), path)
		// Nothing of a failed page is sent.
		if rec.Code != http.StatusInternalServerError || strings.Contains(rec.Body.String(), "<p>") {
			t.Errorf("%s: got %d: %q", path, rec.Code, rec.Body.String())
		}
	}
}
