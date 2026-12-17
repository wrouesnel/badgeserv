// package kongutil provides helper functions for working with the kong parser
package kongutil

import (
	"encoding/json"
	"io"
	"strings"

	"github.com/alecthomas/kong"
	"github.com/pelletier/go-toml/v2"
	"github.com/pkg/errors"
	"go.yaml.in/yaml/v3"
)

var (
	ErrUnsupportedConfigFormat = errors.New("Unsupported config format")
)

// Hybrid returns a Resolver that retrieves values from a supported structured
// datasource: JSON, YAML or TOML.
//
// Hyphens in flag names are replaced with underscores.
func Hybrid(r io.Reader) (kong.Resolver, error) {
	values, err := decodeConfig(r)
	if err != nil {
		return nil, errors.Wrap(err, "Hybrid: configuration could not be decoded into any supported format")
	}

	var f kong.ResolverFunc = func(_ *kong.Context, _ *kong.Path, flag *kong.Flag) (interface{}, error) {
		name := strings.ReplaceAll(flag.Name, "-", "_")
		if raw, ok := values[name]; ok {
			return raw, nil
		}
		// Otherwise a dotted name is a path through nested maps.
		var raw interface{} = values
		for _, part := range strings.Split(name, ".") {
			m, ok := raw.(map[string]interface{})
			if !ok {
				return nil, nil
			}
			if raw, ok = m[part]; !ok {
				return nil, nil
			}
		}
		return raw, nil
	}

	return f, nil
}

func decodeConfig(r io.Reader) (map[string]interface{}, error) {
	values := map[string]interface{}{}

	configBytes, err := io.ReadAll(r)
	if err != nil {
		return nil, errors.Wrap(err, "decodeConfig: failed to read all config bytes")
	}

	// Attempt JSON decoding first
	err = json.Unmarshal(configBytes, &values)
	if err == nil {
		return values, nil
	}

	// Attempt YAML next
	err = yaml.Unmarshal(configBytes, &values)
	if err == nil {
		return values, nil
	}

	// Attempt TOML
	err = toml.Unmarshal(configBytes, &values)
	if err == nil {
		return values, nil
	}

	return nil, ErrUnsupportedConfigFormat
}
