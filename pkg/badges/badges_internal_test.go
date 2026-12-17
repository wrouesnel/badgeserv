package badges

import (
	"strings"
	"testing"

	"github.com/flosch/pongo2/v6"
	"github.com/samber/lo"
)

func newTestConfig() *BadgeConfig {
	return &BadgeConfig{
		FontSize:     11,
		XSpacing:     8,
		DefaultColor: "4c1",
		ColorList:    map[string]string{"red": "e05d44", "blue": "007ec6", "green": "97CA00"},
	}
}

func TestColorsSortedByName(t *testing.T) {
	colors := NewBadgeService(newTestConfig()).Colors()
	want := []ColorMapping{{"blue", "007ec6"}, {"green", "97CA00"}, {"red", "e05d44"}}
	if len(colors) != len(want) {
		t.Fatalf("got %v, want %v", colors, want)
	}
	for i := range want {
		if colors[i] != want[i] {
			t.Errorf("colors[%d] = %v, want %v", i, colors[i], want[i])
		}
	}
}

func TestCreateBadgeColors(t *testing.T) {
	bs := NewBadgeService(newTestConfig())
	for _, tc := range []struct{ color, fill string }{
		{"", `fill="#4c1"`},       // default
		{"red", `fill="#e05d44"`}, // named
		{"abcdef", `fill="#abcdef"`},
	} {
		svg, err := bs.CreateBadge(BadgeDesc{Title: "a", Text: "b", Color: tc.color})
		if err != nil {
			t.Fatal(err)
		}
		if !strings.Contains(svg, tc.fill) {
			t.Errorf("color %q: no %s in %s", tc.color, tc.fill, svg)
		}
	}
}

func TestCreateBadgeEscapesText(t *testing.T) {
	svg, err := NewBadgeService(newTestConfig()).CreateBadge(BadgeDesc{Title: "<a>", Text: "b & c"})
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(svg, "&lt;a&gt;") || !strings.Contains(svg, "b &amp; c") {
		t.Errorf("text not escaped: %s", svg)
	}
}

func TestCreateBadgeWidthGrowsWithText(t *testing.T) {
	bs := NewBadgeService(newTestConfig()).(*badgeService)
	short := bs.fontCalc.TextWidth(11, "i")
	long := bs.fontCalc.TextWidth(11, "WWWW")
	if short <= 0 || long <= short {
		t.Errorf("widths: %q=%d, %q=%d", "i", short, "WWWW", long)
	}
}

func TestCreateBadgeTemplateError(t *testing.T) {
	bs := NewBadgeService(newTestConfig()).(*badgeService)
	// A template which parses but fails when run.
	bs.badgeTemplate = lo.Must(pongo2.FromString(`{{ Title|slice:"x" }}`))
	if _, err := bs.CreateBadge(BadgeDesc{Title: "a"}); err == nil {
		t.Fatal("expected an error")
	}
}
