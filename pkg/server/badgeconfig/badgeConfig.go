package badgeconfig

import (
	stderrors "errors"
	"fmt"
	"os"
	"path/filepath"

	"github.com/go-viper/mapstructure/v2"
	"github.com/pkg/errors"
	"github.com/samber/lo"
	"go.uber.org/zap"
	"go.yaml.in/yaml/v3"
)

var (
	ErrConfigLoading  = errors.New("error while loading configuration")
	ErrDuplicateBadge = errors.New("predefined badge is defined in more than one file")
)

type BadgeDesc struct {
	Label   string `help:"Label template"   mapstructure:"label"`
	Message string `help:"Message template" mapstructure:"message"`
	Color   string `help:"Color template"   mapstructure:"color"`
}

// BadgeExample defines an example of a predefined badge. It can be used to
// present common badges on the main UI. Multiple examples can be defined.
type BadgeExample struct {
	Description string `help:"description of the badge example" mapstructure:"description"`
	Parameters  map[string]string
}

type BadgeDefinition struct {
	BadgeDesc   `mapstructure:",squash"`
	Target      string            `help:"target URL to resolve badge data from"        mapstructure:"target"`
	Proxy       string            `help:"proxy server URL to fetch the target through" mapstructure:"proxy"`
	Parameters  map[string]string `help:"Accepted parameters for the interface"        mapstructure:"parameters"`
	Examples    []BadgeExample    `help:"List of example badges to include"            mapstructure:"examples"`
	Description string            `mapstructure:"description"`
}

type Config struct {
	PredefinedBadges map[string]BadgeDefinition `mapstructure:"predefined_badges"`
}

// Load loads a configuration file from the supplied bytes. Unknown keys are
// an error.
//
//nolint:exhaustruct
func Load(configData []byte) (*Config, error) {
	configMap := make(map[string]interface{})
	if err := yaml.Unmarshal(configData, configMap); err != nil {
		return nil, errors.Wrap(err, "Load: yaml unmarshalling failed")
	}

	cfg := new(Config)
	// The configuration is fixed, so NewDecoder can't fail.
	decoder := lo.Must(mapstructure.NewDecoder(&mapstructure.DecoderConfig{
		ErrorUnused: true,
		Result:      cfg,
	}))
	if err := decoder.Decode(configMap); err != nil {
		return nil, errors.Wrap(err, "Load: config map decoding failed")
	}
	return cfg, nil
}

// LoadDir loads the predefined badge configuration files (*.yml, *.yaml) in a
// directory. Any file which can't be loaded, or a badge name in more than one
// file, makes it fail.
func LoadDir(dirPath string) (*Config, error) {
	logger := zap.L()

	entries, err := os.ReadDir(dirPath)
	if err != nil {
		return nil, errors.Wrap(err, "LoadDir")
	}

	finalConfig := Config{PredefinedBadges: map[string]BadgeDefinition{}}

	loadErrors := []error{}
	for _, entry := range entries {
		switch filepath.Ext(entry.Name()) {
		case ".yml", ".yaml":
		default:
			continue
		}
		configPath := filepath.Join(dirPath, entry.Name())
		logger.Debug("Loading predefined badges from config file", zap.String("config_path", configPath))
		configBytes, err := os.ReadFile(configPath)
		if err != nil {
			loadErrors = append(loadErrors, err)
			continue
		}
		config, err := Load(configBytes)
		if err != nil {
			loadErrors = append(loadErrors, fmt.Errorf("%s: %w", configPath, err))
			continue
		}
		for name, badge := range config.PredefinedBadges {
			if _, found := finalConfig.PredefinedBadges[name]; found {
				loadErrors = append(loadErrors, fmt.Errorf("%s: %w: %s", configPath, ErrDuplicateBadge, name))
				continue
			}
			finalConfig.PredefinedBadges[name] = badge
		}
	}

	if len(loadErrors) > 0 {
		return nil, fmt.Errorf("%w: %w", ErrConfigLoading, stderrors.Join(loadErrors...))
	}

	return &finalConfig, nil
}
