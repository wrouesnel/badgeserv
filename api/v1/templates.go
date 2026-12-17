package api

import (
	"fmt"
	"io"
	"strconv"

	"github.com/flosch/pongo2/v6"
	"github.com/pkg/errors"
	"github.com/samber/lo"
)

const (
	// MaxTemplateLength is the longest user template accepted, in bytes.
	MaxTemplateLength = 1024
	// MaxRenderedLength is the longest a rendered template may be, in bytes.
	MaxRenderedLength = 1024
	// maxFloatDecimals is the most decimal places floatformat will produce.
	maxFloatDecimals = 20
)

var (
	ErrTemplateTooLong = fmt.Errorf("template is longer than %d bytes", MaxTemplateLength)
	ErrRenderedTooLong = fmt.Errorf("rendered template is longer than %d bytes", MaxRenderedLength)
	ErrNoTemplateFiles = errors.New("templates can't load other templates or files")
)

// bannedTags are the pongo2 tags user templates can't use: those which read
// files (include, ssi, import, extends, block), recurse without bound (macro),
// or multiply the work a short template does (for, lorem, and cycle and
// ifchanged, which only work in loops).
//
//nolint:gochecknoglobals
var bannedTags = []string{"include", "ssi", "import", "extends", "block", "macro", "for", "cycle", "ifchanged", "lorem"}

// bannedFilters are the pongo2 filters user templates can't use, since they
// pad their input to any width.
//
//nolint:gochecknoglobals
var bannedFilters = []string{"ljust", "rjust", "center", "stringformat"}

// userTemplates parses user-supplied templates. It can't load templates, and
// bans the tags and filters above.
//
//nolint:gochecknoglobals
var userTemplates = newUserTemplateSet()

// noLoader is a pongo2.TemplateLoader which loads nothing.
type noLoader struct{}

func (noLoader) Abs(_, name string) string { return name }

func (noLoader) Get(string) (io.Reader, error) { return nil, ErrNoTemplateFiles }

func newUserTemplateSet() *pongo2.TemplateSet {
	set := pongo2.NewSet("user", noLoader{})
	// The names are pongo2's built-ins, and the set is new, so these can't fail.
	for _, tag := range bannedTags {
		lo.Must0(set.BanTag(tag))
	}
	for _, filter := range bannedFilters {
		lo.Must0(set.BanFilter(filter))
	}
	return set
}

//nolint:gochecknoinits
func init() {
	// Filters are global in pongo2, so this replaces floatformat for every
	// template set: no template here needs more decimals.
	lo.Must0(pongo2.ReplaceFilter("floatformat", filterFloatformat))
}

// filterFloatformat is pongo2's floatformat, which formats a number with the
// parameter's number of decimal places (trimming a whole number if it's zero,
// negative or not a number), limited to maxFloatDecimals places.
func filterFloatformat(in *pongo2.Value, param *pongo2.Value) (*pongo2.Value, *pongo2.Error) {
	val := in.Float()

	decimals := -1
	if !param.IsNil() {
		decimals = param.Integer()
	}
	trim := !param.IsNumber()
	if decimals <= 0 {
		decimals = -decimals
		trim = true
	}
	if decimals > maxFloatDecimals {
		return nil, &pongo2.Error{
			Sender:    "filter:floatformat",
			OrigError: fmt.Errorf("at most %d decimal places", maxFloatDecimals),
		}
	}

	if trim && float64(int(val)) == val {
		return pongo2.AsValue(in.Integer()), nil
	}
	return pongo2.AsValue(strconv.FormatFloat(val, 'f', decimals, 64)), nil
}

// ParseTextTemplate parses a user-supplied pongo2 template which renders plain
// text: badge text, colors and target URLs. Autoescaping is off, since the
// result is escaped where it is used (the badge SVG escapes its text once).
func ParseTextTemplate(templateString string) (*pongo2.Template, error) {
	if len(templateString) > MaxTemplateLength {
		return nil, ErrTemplateTooLong
	}
	// Parse the template alone first, so errors are reported as the user wrote it.
	if _, err := userTemplates.FromString(templateString); err != nil {
		return nil, err //nolint:wrapcheck
	}
	// The template parsed alone, so it parses wrapped.
	return lo.Must(userTemplates.FromString("{% autoescape off %}" + templateString + "{% endautoescape %}")), nil
}

// executeTextTemplate runs a template from ParseTextTemplate, and limits the
// length of its result.
func executeTextTemplate(tmpl *pongo2.Template, templateCtx pongo2.Context) (string, error) {
	result, err := tmpl.Execute(templateCtx)
	if err != nil {
		return "", err //nolint:wrapcheck
	}
	if len(result) > MaxRenderedLength {
		return "", ErrRenderedTooLong
	}
	return result, nil
}
