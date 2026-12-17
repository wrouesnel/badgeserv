package badgeconfig_test

import (
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/wrouesnel/badgeserv/pkg/server/badgeconfig"
)

func TestLoadDirReadsYmlAndYaml(t *testing.T) {
	cfg, err := badgeconfig.LoadDir("testdata")
	if err != nil {
		t.Fatal(err)
	}
	if len(cfg.PredefinedBadges) != 2 {
		t.Fatalf("loaded %d badges, want 2: %v", len(cfg.PredefinedBadges), cfg.PredefinedBadges)
	}
	if cfg.PredefinedBadges["two"].Proxy != "socks5://proxy:1080" {
		t.Errorf("proxy not loaded: %+v", cfg.PredefinedBadges["two"])
	}
}

func TestLoadRejectsUnknownKeys(t *testing.T) {
	if _, err := badgeconfig.Load([]byte("predefined_badges:\n  x:\n    targt: oops\n")); err == nil {
		t.Fatal("expected an error for an unknown key")
	}
}

func writeFiles(t *testing.T, files map[string]string) string {
	t.Helper()
	dir := t.TempDir()
	for name, content := range files {
		if err := os.WriteFile(filepath.Join(dir, name), []byte(content), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	return dir
}

func TestLoadDirFields(t *testing.T) {
	dir := writeFiles(t, map[string]string{
		"badge.yml": `predefined_badges:
  status:
    description: Service status
    target: "http://example.com/{{ name }}"
    label: "{{ r.name }}"
    message: "{{ r.status }}"
    color: green
    parameters:
      name: the service name
    examples:
      - description: The API
        parameters:
          name: api
`,
		"README.md":  "not a badge file",
		"other.json": `{"predefined_badges": {"x": {"target": "nope"}}}`,
	})
	cfg, err := badgeconfig.LoadDir(dir)
	if err != nil {
		t.Fatal(err)
	}
	want := badgeconfig.BadgeDefinition{
		BadgeDesc:   badgeconfig.BadgeDesc{Label: "{{ r.name }}", Message: "{{ r.status }}", Color: "green"},
		Target:      "http://example.com/{{ name }}",
		Parameters:  map[string]string{"name": "the service name"},
		Examples:    []badgeconfig.BadgeExample{{Description: "The API", Parameters: map[string]string{"name": "api"}}},
		Description: "Service status",
	}
	if len(cfg.PredefinedBadges) != 1 || !reflect.DeepEqual(cfg.PredefinedBadges["status"], want) {
		t.Errorf("got %+v, want only status: %+v", cfg.PredefinedBadges, want)
	}
}

func TestLoadDirDuplicateNames(t *testing.T) {
	dir := writeFiles(t, map[string]string{
		"a.yml":  "predefined_badges:\n  x:\n    message: first\n  y:\n    message: kept\n",
		"b.yaml": "predefined_badges:\n  x:\n    message: second\n",
	})
	_, err := badgeconfig.LoadDir(dir)
	if !errors.Is(err, badgeconfig.ErrDuplicateBadge) || !strings.Contains(err.Error(), "b.yaml") || !strings.Contains(err.Error(), ": x") {
		t.Errorf("got %v, want ErrDuplicateBadge for x in b.yaml", err)
	}
}

func TestLoadDirErrors(t *testing.T) {
	if _, err := badgeconfig.LoadDir(filepath.Join(t.TempDir(), "missing")); err == nil {
		t.Error("expected an error for a missing directory")
	}

	dir := writeFiles(t, map[string]string{
		"good.yml": "predefined_badges:\n  x:\n    message: ok\n",
		"bad.yml":  "predefined_badges: [unclosed\n",
	})
	// A directory with a badge file's name can't be read.
	if err := os.Mkdir(filepath.Join(dir, "dir.yaml"), 0o700); err != nil {
		t.Fatal(err)
	}
	_, err := badgeconfig.LoadDir(dir)
	if !errors.Is(err, badgeconfig.ErrConfigLoading) {
		t.Fatalf("got %v, want ErrConfigLoading", err)
	}
	for _, name := range []string{"bad.yml", "dir.yaml"} {
		if !strings.Contains(err.Error(), name) {
			t.Errorf("error doesn't name %s: %v", name, err)
		}
	}
}

func TestLoadRejectsWrongTypes(t *testing.T) {
	if _, err := badgeconfig.Load([]byte("predefined_badges:\n  x:\n    parameters: [a, b]\n")); err == nil {
		t.Fatal("expected an error for a list of parameters")
	}
}
