package entrypoint_test

import (
	"bytes"
	"context"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/wrouesnel/badgeserv/pkg/entrypoint"
)

// isolate runs the test in an empty directory, with an empty home and no
// configuration file from the environment.
func isolate(t *testing.T) string {
	t.Helper()
	dir := t.TempDir()
	t.Chdir(dir)
	t.Setenv("HOME", dir)
	t.Setenv("XDG_CONFIG_HOME", filepath.Join(dir, ".config"))
	t.Setenv("XDG_CONFIG_DIRS", filepath.Join(dir, "etc"))
	t.Setenv("BADGESERV_CONFIGFILE", "")
	return dir
}

func run(t *testing.T, args ...string) (int, string, string) {
	t.Helper()
	var stdout, stderr bytes.Buffer
	code := entrypoint.Entrypoint(context.Background(), args, &stdout, &stderr)
	return code, stdout.String(), stderr.String()
}

func TestUsage(t *testing.T) {
	isolate(t)
	if code, stdout, _ := run(t, "api", "--help"); code != 0 || !strings.Contains(stdout, "Usage: badgeserv api") || !strings.Contains(stdout, "--[no-]http.allow-private-targets") {
		t.Errorf("--help: got %d: %s", code, stdout)
	}
	if code, _, stderr := run(t, "--bogus"); code != 80 || !strings.Contains(stderr, "unknown flag --bogus") {
		t.Errorf("--bogus: got %d: %s", code, stderr)
	}
}

func TestDebugAssets(t *testing.T) {
	isolate(t)
	if code, stdout, _ := run(t, "debug", "assets", "list"); code != 0 || !strings.Contains(stdout, "badges/badge.svg.p2\n") {
		t.Errorf("list: got %d: %.200s", code, stdout)
	}
	if code, stdout, _ := run(t, "debug", "assets", "cat", "badges/badge.svg.p2"); code != 0 || !strings.Contains(stdout, "<svg") {
		t.Errorf("cat: got %d: %.200s", code, stdout)
	}
	if code, _, stderr := run(t, "debug", "assets", "cat", "missing"); code != 1 || !strings.Contains(stderr, "Error from command") {
		t.Errorf("cat missing: got %d: %s", code, stderr)
	}
	// There's no ./assets to list.
	if code, _, _ := run(t, "--assets.use-filesystem", "debug", "assets", "list"); code != 1 {
		t.Errorf("list from a missing directory: got %d", code)
	}
}

func TestLoggingLevel(t *testing.T) {
	isolate(t)
	if code, _, stderr := run(t, "--logging.level=nonsense", "debug", "assets", "list"); code != 1 || !strings.Contains(stderr, "--logging.level") {
		t.Errorf("got %d: %s", code, stderr)
	}
	// Logs go to stderr, as configured.
	if code, _, stderr := run(t, "--logging.format=console", "debug", "assets", "list"); code != 0 || !strings.Contains(stderr, "\tinfo\t") || strings.HasPrefix(stderr, "{") {
		t.Errorf("console: got %d: %s", code, stderr)
	}
	if code, _, stderr := run(t, "--logging.level=warn", "debug", "assets", "list"); code != 0 || stderr != "" {
		t.Errorf("warn: got %d: %s", code, stderr)
	}
	if code, _, stderr := run(t, "debug", "assets", "list"); code != 0 || !strings.HasPrefix(stderr, `{"level":"info"`) {
		t.Errorf("json: got %d: %s", code, stderr)
	}
}

func TestConfigFiles(t *testing.T) {
	dir := isolate(t)

	// A config file in the home directory is read.
	if err := os.WriteFile(filepath.Join(dir, ".badgeserv.yml"), []byte("logging:\n  level: nonsense\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if code, _, stderr := run(t, "debug", "assets", "list"); code != 1 || !strings.Contains(stderr, "nonsense") {
		t.Errorf("home config: got %d: %s", code, stderr)
	}

	// BADGESERV_CONFIGFILE replaces the search.
	configFile := filepath.Join(dir, "other.json")
	if err := os.WriteFile(configFile, []byte(`{"logging": {"format": "console"}}`), 0o600); err != nil {
		t.Fatal(err)
	}
	t.Setenv("BADGESERV_CONFIGFILE", configFile)
	if code, _, stderr := run(t, "debug", "assets", "list"); code != 0 || strings.HasPrefix(stderr, "{") {
		t.Errorf("config file from the environment: got %d: %s", code, stderr)
	}

	// A file which isn't valid configuration stops it.
	if err := os.WriteFile(configFile, []byte("[unclosed"), 0o600); err != nil {
		t.Fatal(err)
	}
	if code, _, stderr := run(t, "debug", "assets", "list"); code != 1 || !strings.Contains(stderr, "error loading configuration") {
		t.Errorf("invalid config file: got %d: %s", code, stderr)
	}
}

// freePort returns a port which was free a moment ago.
func freePort(t *testing.T) string {
	t.Helper()
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer listener.Close()
	return strconv.Itoa(listener.Addr().(*net.TCPAddr).Port)
}

// waitReady waits for a server on port to be ready.
func waitReady(t *testing.T, port string) {
	t.Helper()
	for deadline := time.Now().Add(10 * time.Second); time.Now().Before(deadline); time.Sleep(20 * time.Millisecond) {
		if resp, err := http.Get("http://127.0.0.1:" + port + "/-/ready"); err == nil { //nolint:noctx
			resp.Body.Close()
			return
		}
	}
	t.Fatal("server didn't start")
}

func TestAPICommand(t *testing.T) {
	dir := isolate(t)
	port := freePort(t)
	ctx, cancel := context.WithCancel(context.Background())
	exited := make(chan int, 1)
	go func() {
		exited <- entrypoint.Entrypoint(ctx, []string{"api", "--host=127.0.0.1", "--port=" + port, "--badge-config-dir=" + dir}, &bytes.Buffer{}, &bytes.Buffer{})
	}()
	waitReady(t, port)
	cancel()
	if code := <-exited; code != 0 {
		t.Errorf("got %d", code)
	}

	// A port in use is an error.
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer listener.Close()
	inUse := strconv.Itoa(listener.Addr().(*net.TCPAddr).Port)
	if code, _, _ := run(t, "api", "--host=127.0.0.1", "--port="+inUse); code != 1 {
		t.Errorf("port in use: got %d", code)
	}
}
