// package entrypoint is the actual entrypoint for the command line application
package entrypoint

import (
	"context"
	"fmt"
	"io"
	"os"
	"path"
	"strings"

	"github.com/alecthomas/kong"
	gap "github.com/muesli/go-app-paths"
	"github.com/samber/lo"
	"github.com/wrouesnel/badgeserv/assets"
	"github.com/wrouesnel/badgeserv/pkg/badges"
	"github.com/wrouesnel/badgeserv/pkg/kongutil"
	"github.com/wrouesnel/badgeserv/pkg/server"
	"github.com/wrouesnel/badgeserv/version"
	"go.uber.org/zap"
	"go.uber.org/zap/zapcore"
)

// cliConfig is the command line.
type cliConfig struct {
	Logging struct {
		Level  string `default:"info" help:"logging level"`
		Format string `default:"json" enum:"console,json"  help:"logging format (${enum})"`
	} `embed:"" prefix:"logging."`

	Assets assets.Config      `embed:"" prefix:"assets."`
	Badges badges.BadgeConfig `embed:"" prefix:"badges."`

	BadgeConfigDir string `help:"Path to the predefined badge configuration directory" type:"existingdir"`

	Debug struct {
		Assets struct {
			List struct {
			} `cmd:"" help:"list embedded files in the binary"`
			Cat struct {
				Filename string `arg:"" help:"embedded file to emit to stdout" name:"filename"`
			} `cmd:"" help:"output the specifid file to stdout"`
		} `cmd:""`
	} `cmd:""`

	API server.APIServerConfig `cmd:"" help:"Launch the web API"`
}

func configFileName(prefix string, ext string) string {
	return fmt.Sprintf("%s%s.%s", prefix, version.Name, ext)
}

// configDirListGet returns the configuration files to look for: in the
// current directory, the home directory and the user's config directories.
func configDirListGet() []string {
	// An error (there's none on Unix) leaves only the current and home
	// directories.
	baseConfigDirs, _ := gap.NewScope(gap.User, version.Name).ConfigDirs()

	supportedFmts := []string{"json", "yml", "yaml", "toml"}

	normConfigFiles := []string{}
	for _, configDir := range baseConfigDirs {
		normConfigFiles = append(normConfigFiles, lo.Map(supportedFmts, func(ext string, _ int) string {
			return path.Join(configDir, configFileName("", ext))
		})...)
	}

	curDirConfigFiles := lo.Map(supportedFmts, func(ext string, _ int) string {
		return configFileName(".", ext)
	})

	homeDirConfigFiles := lo.Map(curDirConfigFiles, func(configFileName string, _ int) string {
		return path.Join(os.Getenv("HOME"), configFileName)
	})

	configFiles := curDirConfigFiles
	configFiles = append(configFiles, homeDirConfigFiles...)
	configFiles = append(configFiles, normConfigFiles...)

	return configFiles
}

// Exit codes.
const (
	exitOK    = 0
	exitError = 1
)

// Entrypoint runs the command line args until the command finishes or ctx is
// done, and returns the exit code: 0 on success, 1 on an error, and kong's
// code on a usage error (80) or --help (0).
func Entrypoint(ctx context.Context, args []string, stdOut io.Writer, stdErr io.Writer) int {
	configDirs := configDirListGet()
	configfileEnvVar := fmt.Sprintf("%s_%s", strings.ToUpper(version.Name), "CONFIGFILE")
	if os.Getenv(configfileEnvVar) != "" {
		configDirs = []string{os.Getenv(configfileEnvVar)}
	}

	var cli cliConfig
	exitCode := -1
	parser, err := kong.New(&cli,
		kong.Name(version.Name),
		kong.Description(version.Description),
		kong.Configuration(kongutil.Hybrid, configDirs...),
		kong.Writers(stdOut, stdErr),
		kong.Exit(func(code int) {
			if exitCode < 0 {
				exitCode = code
			}
		}))
	if err != nil {
		// Only a configuration file can make this fail.
		_, _ = fmt.Fprintf(stdErr, "%s: error loading configuration: %v\n", version.Name, err)
		return exitError
	}
	kongCtx, err := parser.Parse(args)
	parser.FatalIfErrorf(err)
	if exitCode >= 0 {
		// --help or a usage error.
		return exitCode
	}

	// Initialize logging as soon as possible, to stdErr.
	level, err := zapcore.ParseLevel(cli.Logging.Level)
	if err != nil {
		_, _ = fmt.Fprintf(stdErr, "%s: --logging.level: %v\n", version.Name, err)
		return exitError
	}
	encoderConfig := zap.NewProductionEncoderConfig()
	encoder := zapcore.NewJSONEncoder(encoderConfig)
	if cli.Logging.Format == "console" { // Kong has checked it's console or json.
		encoder = zapcore.NewConsoleEncoder(encoderConfig)
	}
	logger := zap.New(zapcore.NewCore(encoder, zapcore.Lock(zapcore.AddSync(stdErr)), level),
		zap.AddCaller(), zap.AddStacktrace(zapcore.ErrorLevel))

	// Install as the global logger
	zap.ReplaceGlobals(logger)

	logger.Info("Using config paths", zap.Strings("configDirs", configDirs))

	logger.Info("Configuring asset handling", zap.Bool("use-filesystem", cli.Assets.UseFilesystem))
	assets.UseFilesystem(cli.Assets.UseFilesystem)

	if err := dispatchCommands(ctx, kongCtx.Command(), &cli, stdOut); err != nil {
		logger.Error("Error from command", zap.Error(err))
		return exitError
	}

	logger.Info("Exiting normally")
	return exitOK
}
