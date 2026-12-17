package assets_test

import (
	"bytes"
	"os"
	"path/filepath"
	"testing"

	"github.com/wrouesnel/badgeserv/assets"
)

func TestEmbeddedAssets(t *testing.T) {
	content, err := assets.ReadFile("badges/badge.svg.p2")
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Contains(content, []byte("<svg")) {
		t.Errorf("unexpected badge template: %s", content)
	}
	if _, err := assets.ReadFile("no/such/file"); err == nil {
		t.Error("expected an error for a missing file")
	}
}

func TestFilesystemAssets(t *testing.T) {
	// Filesystem assets are read from ./assets.
	dir := t.TempDir()
	if err := os.MkdirAll(filepath.Join(dir, "assets", "web"), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "assets", "web", "x.txt"), []byte("from disk"), 0o600); err != nil {
		t.Fatal(err)
	}
	t.Chdir(dir)

	assets.UseFilesystem(true)
	t.Cleanup(func() { assets.UseFilesystem(false) })

	content, err := assets.ReadFile("web/x.txt")
	if err != nil || string(content) != "from disk" {
		t.Errorf("got %q, %v", content, err)
	}
	if _, err := assets.ReadFile("badges/badge.svg.p2"); err == nil {
		t.Error("embedded files should not be visible")
	}
}

func TestReadFileOfDirectory(t *testing.T) {
	if _, err := assets.ReadFile("web"); err == nil {
		t.Error("expected an error reading a directory")
	}
}
