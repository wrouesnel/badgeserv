package badgeconfig_test

import (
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
