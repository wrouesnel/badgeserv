package server

import (
	"strings"
	"testing"

	"github.com/wrouesnel/badgeserv/api/v1"
)

func TestRenderPongoHelpErrors(t *testing.T) {
	for name, tc := range map[string]struct {
		sample   string
		template string
		want     string
	}{
		"bad sample":    {"{not json", "x", "sample response"},
		"parse error":   {"{}", "{% if %}", "parsing"},
		"execute error": {`{"a": "b"}`, `{{ r.a|slice:"x" }}`, "executing"},
	} {
		t.Run(name, func(t *testing.T) {
			_, err := renderPongoHelp(tc.sample, []PongoHelpExample{{Template: tc.template}})
			if err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Errorf("got %v, want an error mentioning %q", err, tc.want)
			}
		})
	}
}

func TestPongoHelpFiltersUsable(t *testing.T) {
	// Every filter the help lists works in a user template.
	for _, filter := range pongoHelpFilters {
		if _, err := api.ParseTextTemplate("{{ 1|" + filter + " }}"); err != nil {
			t.Errorf("filter %s: %v", filter, err)
		}
	}
}
