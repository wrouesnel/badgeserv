package kongutil_test

import (
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/alecthomas/kong"
	"github.com/wrouesnel/badgeserv/pkg/kongutil"
)

type testCLI struct {
	Top     string        `default:"top-default"`
	DashKey string        `default:"dash-default"`
	Timeout time.Duration `default:"1s"`
	HTTP    struct {
		Timeout time.Duration `default:"3s"`
		Agent   string        `default:"agent-default"`
	} `embed:"" prefix:"http."`
}

func parse(t *testing.T, config string) testCLI {
	t.Helper()
	resolver, err := kongutil.Hybrid(strings.NewReader(config))
	if err != nil {
		t.Fatal(err)
	}
	var cli testCLI
	parser, err := kong.New(&cli, kong.Resolvers(resolver))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := parser.Parse(nil); err != nil {
		t.Fatal(err)
	}
	return cli
}

func TestHybridFormats(t *testing.T) {
	for name, config := range map[string]string{
		"json": `{"top": "t", "dash_key": "d", "http": {"timeout": "5s"}}`,
		"yaml": "top: t\ndash_key: d\nhttp:\n  timeout: 5s\n",
		"toml": "top = \"t\"\ndash_key = \"d\"\n[http]\ntimeout = \"5s\"\n",
	} {
		t.Run(name, func(t *testing.T) {
			cli := parse(t, config)
			if cli.Top != "t" || cli.DashKey != "d" || cli.HTTP.Timeout != 5*time.Second {
				t.Errorf("got %+v", cli)
			}
			if cli.HTTP.Agent != "agent-default" || cli.Timeout != time.Second {
				t.Errorf("unset values should keep defaults: %+v", cli)
			}
		})
	}
}

func TestHybridDottedKey(t *testing.T) {
	if cli := parse(t, `{"http.agent": "flat"}`); cli.HTTP.Agent != "flat" {
		t.Errorf("got %+v", cli)
	}
}

func TestHybridNonMapParent(t *testing.T) {
	// "http" isn't a map, so http.* flags aren't set from it.
	cli := parse(t, `{"http": "5s"}`)
	if cli.HTTP.Timeout != 3*time.Second || cli.HTTP.Agent != "agent-default" {
		t.Errorf("got %+v", cli)
	}
}

func TestHybridUnsupported(t *testing.T) {
	if _, err := kongutil.Hybrid(strings.NewReader("[unclosed")); !errors.Is(err, kongutil.ErrUnsupportedConfigFormat) {
		t.Errorf("got %v, want ErrUnsupportedConfigFormat", err)
	}
}

type failingReader struct{}

func (failingReader) Read([]byte) (int, error) { return 0, errors.New("read failed") }

func TestHybridReadError(t *testing.T) {
	if _, err := kongutil.Hybrid(failingReader{}); err == nil || !strings.Contains(err.Error(), "read failed") {
		t.Errorf("got %v", err)
	}
}
