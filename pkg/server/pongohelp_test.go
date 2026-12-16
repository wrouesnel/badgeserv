package server_test

import (
	"testing"

	"github.com/wrouesnel/badgeserv/pkg/server"
)

func TestPongoHelpExamplesRender(t *testing.T) {
	help, err := server.NewPongoHelp()
	if err != nil {
		t.Fatal(err)
	}
	want := map[string]string{
		"{{ r.version }}":                                                "1.2.3",
		`{{ r.tags|join:", " }}`:                                         "stable, linux",
		`{{ r.build.coverage|floatformat:1 }}%`:                          "87.5%",
		`{{ r.missing|default:"unknown" }}`:                              "unknown",
		"{{ r.tests.passed }}/{{ r.tests.passed + r.tests.failed }}":     "120/123",
		`{% if r.tests.failed > 0 %}red{% else %}brightgreen{% endif %}`: "red",
	}
	for _, example := range help.Examples {
		if example.Result == "" {
			t.Errorf("example %q renders empty", example.Template)
		}
		if w, ok := want[example.Template]; ok && example.Result != w {
			t.Errorf("example %q renders %q, want %q", example.Template, example.Result, w)
		}
	}
}
