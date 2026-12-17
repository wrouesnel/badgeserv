package server

import (
	"github.com/flosch/pongo2/v6"
	"github.com/pkg/errors"
	"github.com/wrouesnel/badgeserv/api/v1"
)

// pongoHelpSampleResponse is the sample target response the inline pongo2
// help renders its examples against.
const pongoHelpSampleResponse = `{
  "name": "badgeserv",
  "version": "1.2.3",
  "build": {"status": "passing", "coverage": 87.456},
  "tests": {"passed": 120, "failed": 3},
  "tags": ["stable", "linux"],
  "open_issues": 0
}`

// PongoHelpExample is one example template of the inline pongo2 help.
type PongoHelpExample struct {
	Template    string
	Description string
	// Result is the template rendered against pongoHelpSampleResponse.
	Result string
}

// PongoHelp is the inline pongo2 help shown with dynamic badges.
type PongoHelp struct {
	ResponseName   string
	SampleResponse string
	Examples       []PongoHelpExample
	Filters        []string
}

//nolint:gochecknoglobals
var pongoHelpExamples = []PongoHelpExample{
	{Template: "{{ r.version }}", Description: "A field of the response."},
	{Template: "v{{ r.version }}", Description: "Templates mix text and values."},
	{Template: "{{ r.build.status }}", Description: "Nested objects are reached with dots."},
	{Template: "{{ r.tags.0 }}", Description: "So are list elements, by their index."},
	{Template: `{{ r.tags|join:", " }}`, Description: "Filters transform values: join a list."},
	{Template: `{{ r.build.coverage|floatformat:1 }}%`, Description: "Round a number."},
	{Template: "{{ r.build.status|upper }}", Description: "Change case with upper, lower, title or capfirst."},
	{Template: `{{ r.missing|default:"unknown" }}`, Description: "Fall back when a value is missing or empty."},
	{Template: "{{ r.tests.passed }}/{{ r.tests.passed + r.tests.failed }}", Description: "Arithmetic works in expressions."},
	{Template: "{{ r.tags|length }} tag{{ r.tags|length|pluralize }}", Description: "Count a list, and pluralize words."},
	{Template: `{% if r.tests.failed > 0 %}red{% else %}brightgreen{% endif %}`, Description: "Conditions: useful to pick the color."},
	{Template: `{{ r.open_issues|yesno:"has issues,no issues" }}`, Description: "Map a truthy value to one of two words."},
	{Template: `{% if r.build.coverage >= 80 %}green{% elif r.build.coverage >= 50 %}yellow{% else %}red{% endif %}`, Description: "Choose between several colors by thresholds."},
}

// pongoHelpFilters are the pongo2 built-in filters useful in badges: those
// which only produce HTML, and those banned from user templates (api's
// bannedFilters), are left out.
//
//nolint:gochecknoglobals
var pongoHelpFilters = []string{
	"add", "capfirst", "cut", "date", "default", "default_if_none", "divisibleby", "first",
	"float", "floatformat", "get_digit", "integer", "join", "last", "length", "length_is",
	"lower", "make_list", "pluralize", "slice", "split", "time", "title",
	"truncatechars", "truncatewords", "upper", "urlencode", "wordcount", "yesno",
}

// NewPongoHelp renders the inline pongo2 help's examples.
func NewPongoHelp() (*PongoHelp, error) {
	return renderPongoHelp(pongoHelpSampleResponse, pongoHelpExamples)
}

// renderPongoHelp renders examples against sampleResponse.
func renderPongoHelp(sampleResponse string, exampleTemplates []PongoHelpExample) (*PongoHelp, error) {
	response, err := api.DecodeTargetResponse([]byte(sampleResponse))
	if err != nil {
		return nil, errors.Wrap(err, "NewPongoHelp: sample response")
	}

	examples := make([]PongoHelpExample, 0, len(exampleTemplates))
	for _, example := range exampleTemplates {
		tmpl, err := api.ParseTextTemplate(example.Template)
		if err != nil {
			return nil, errors.Wrapf(err, "NewPongoHelp: parsing %q", example.Template)
		}
		result, err := tmpl.Execute(pongo2.Context{api.DynamicBadgeResponseName: response})
		if err != nil {
			return nil, errors.Wrapf(err, "NewPongoHelp: executing %q", example.Template)
		}
		example.Result = result
		examples = append(examples, example)
	}

	return &PongoHelp{
		ResponseName:   api.DynamicBadgeResponseName,
		SampleResponse: sampleResponse,
		Examples:       examples,
		Filters:        pongoHelpFilters,
	}, nil
}
