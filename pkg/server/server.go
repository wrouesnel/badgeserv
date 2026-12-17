package server

import (
	"context"
	"fmt"
	"io"
	"io/fs"
	"net"
	"strconv"
	"time"

	"github.com/brpaz/echozap"
	"github.com/flosch/pongo2/v6"
	"github.com/go-resty/resty/v2"
	"github.com/labstack/echo-contrib/echoprometheus"
	"github.com/labstack/echo/v4"
	"github.com/pkg/errors"
	"github.com/prometheus/client_golang/prometheus"
	"github.com/prometheus/client_golang/prometheus/collectors"
	"github.com/samber/lo"
	"github.com/wrouesnel/badgeserv/api/v1"
	"github.com/wrouesnel/badgeserv/assets"
	"github.com/wrouesnel/badgeserv/pkg/badges"
	"github.com/wrouesnel/badgeserv/pkg/pongorenderer"
	"github.com/wrouesnel/badgeserv/pkg/server/badgeconfig"
	"github.com/wrouesnel/badgeserv/version"
	"go.uber.org/zap"
	"go.withmatt.com/httpheaders"
)

// APIServerConfig configures local hosting parameters of the API server.
type APIServerConfig struct {
	Prefix string `help:"Prefix the API is bing served under, if any"`
	Host   string `default:""                                         help:"Host the API should be served on"`
	Port   int    `default:"8080"                                     help:"Port to serve on"`

	HTTPClient APIHTTPClientConfig `embed:"" prefix:"http."`
}

// APIHTTPClientConfig configures the outbound HTTP request globals.
type APIHTTPClientConfig struct {
	Timeout   time.Duration `default:"3s" help:"Default HTTP request timeout"`
	UserAgent string        `default:""   help:"User Agent string to send with requests"`
	// AllowRequestProxy lets dynamic badge requests name a proxy server.
	AllowRequestProxy bool `default:"false" help:"Allow dynamic badge requests to specify a proxy server" negatable:""`
	// AllowPrivateTargets lets dynamic badge requests fetch from non-public addresses.
	AllowPrivateTargets bool `default:"false" help:"Allow dynamic badge requests to fetch from loopback, private and other non-public addresses (predefined badges always can)" negatable:""`
}

func loadBadgeConfig(badgeConfigDir string) (*badgeconfig.Config, error) {
	logger := zap.L()
	var predefinedBadgeConfig *badgeconfig.Config
	if badgeConfigDir != "" {
		logger.Info("Loading predefined badge configs")
		var err error
		predefinedBadgeConfig, err = badgeconfig.LoadDir(badgeConfigDir)
		if err != nil {
			logger.Error("Fatal error loading predefined badge configuration")
			return predefinedBadgeConfig, errors.Wrap(err, "badgeconfig")
		}
	} else {
		logger.Info("No predefined badge configs")
		predefinedBadgeConfig = &badgeconfig.Config{PredefinedBadges: map[string]badgeconfig.BadgeDefinition{}}
	}
	return predefinedBadgeConfig, nil
}

// listen opens the server's listener. Tests replace it.
var listen = net.Listen //nolint:gochecknoglobals

// Server timeouts. Writes allow for a dynamic badge's target request.
const (
	readHeaderTimeout = 10 * time.Second
	readTimeout       = 30 * time.Second
	writeTimeout      = 60 * time.Second
	idleTimeout       = 120 * time.Second
)

// shutdownTimeout bounds how long in-flight requests get to finish on
// shutdown. Tests shorten it.
var shutdownTimeout = 10 * time.Second //nolint:gochecknoglobals

// API serves the API until ctx is done, then shuts down gracefully. It returns
// an error if it can't start or the listener fails.
func API(ctx context.Context, serverConfig APIServerConfig, badgeConfig badges.BadgeConfig, assetConfig assets.Config, badgeConfigDir string) error {
	logger := zap.L()

	predefinedBadgeConfig, err := loadBadgeConfig(badgeConfigDir)
	if err != nil {
		return errors.Wrap(err, "API")
	}

	logger.Debug("Configuring API REST client")
	httpClient := resty.New()
	if serverConfig.HTTPClient.UserAgent == "" {
		httpClient.SetHeader(httpheaders.UserAgent, fmt.Sprintf("%s/%s", version.Name, version.Version))
	} else {
		httpClient.SetHeader(httpheaders.UserAgent, serverConfig.HTTPClient.UserAgent)
	}
	httpClient.SetTimeout(serverConfig.HTTPClient.Timeout)
	logger.Info("HTTP client initialized",
		zap.Bool("allow_request_proxy", serverConfig.HTTPClient.AllowRequestProxy),
		zap.Bool("allow_private_targets", serverConfig.HTTPClient.AllowPrivateTargets))

	badgeService := badges.NewBadgeService(&badgeConfig)

	logger.Debug("Creating API config")
	apiInstance, apiPrefix := api.NewAPI(&api.Config{
		BadgeService:     badgeService,
		HTTPClient:       httpClient,
		PredefinedBadges: predefinedBadgeConfig,

		AllowRequestProxy:   serverConfig.HTTPClient.AllowRequestProxy,
		AllowPrivateTargets: serverConfig.HTTPClient.AllowPrivateTargets,
	})

	templateGlobals := make(pongo2.Context)
	templateGlobals["ApiBasePath"] = apiBasePath(serverConfig.Prefix, apiPrefix)
	templateGlobals["Version"] = map[string]string{
		"Version":     version.Version,
		"Name":        version.Name,
		"Description": version.Description,
	}
	templateGlobals["AllowRequestProxy"] = serverConfig.HTTPClient.AllowRequestProxy
	templateGlobals["Colors"] = badgeService.Colors
	// The help's examples are fixed, and tested to render.
	templateGlobals["PongoHelp"] = lo.Must(NewPongoHelp())
	templateGlobals["PredefinedBadges"] = api.PredefinedBadgeList(predefinedBadgeConfig)

	e := NewEcho(assetConfig, templateGlobals, APIConfigure(serverConfig, apiInstance, apiPrefix))

	logger.Info("Starting API server")
	return Serve(ctx, e, net.JoinHostPort(serverConfig.Host, strconv.Itoa(serverConfig.Port)))
}

// apiBasePath is the path the API is served under.
func apiBasePath(prefix string, apiVersion string) string {
	return fmt.Sprintf("%s/api/%s", prefix, apiVersion)
}

// APIConfigure returns a function which adds the API and its Swagger UI to a
// server.
func APIConfigure[T api.ServerInterface](serverConfig APIServerConfig, apiInstance T, apiPrefix string) func(e *echo.Echo) {
	return func(e *echo.Echo) {
		var logger = zap.L().With(zap.String("subsystem", "server"))

		fullAPIPrefix := apiBasePath(serverConfig.Prefix, apiPrefix)
		logger.Info("Initializing API with apiPrefix",
			zap.String("configured_prefix", serverConfig.Prefix),
			zap.String("api_prefix", apiPrefix),
			zap.String("api_basepath", fullAPIPrefix))

		api.RegisterHandlersWithBaseURL(e, apiInstance, fullAPIPrefix)
		// Add the Swagger API as the frontend.
		uiPrefix := fmt.Sprintf("%s/ui", fullAPIPrefix)
		uiHandler := EchoSwaggerUIHandler(uiPrefix, api.OpenAPISpec)
		e.GET(uiPrefix, uiHandler)
		e.GET(fmt.Sprintf("%s/*", uiPrefix), uiHandler)
		logger.Info("Swagger UI configured apiPrefix", zap.String("ui_path", uiPrefix))
	}
}

// NewEcho returns an Echo server with the standard endpoints (index, static
// files, metrics, health checks), configured further by configFns.
func NewEcho(assetConfig assets.Config, templateGlobals pongo2.Context, configFns ...func(e *echo.Echo)) *echo.Echo {
	e := echo.New()
	e.Server.ReadHeaderTimeout = readHeaderTimeout
	e.Server.ReadTimeout = readTimeout
	e.Server.WriteTimeout = writeTimeout
	e.Server.IdleTimeout = idleTimeout
	e.HideBanner = true
	e.HidePort = true
	e.Logger.SetOutput(io.Discard)

	// Configure main renderer to use pongo2. web is a directory of the assets.
	webAssets := lo.Must(fs.Sub(assets.Assets(), "web"))
	webTemplateSet := pongo2.NewSet("web", pongo2.NewFSLoader(webAssets))
	webTemplateSet.Debug = assetConfig.DebugTemplates
	webTemplateSet.Globals = templateGlobals
	e.Renderer = pongorenderer.NewRenderer(webTemplateSet)

	// Setup Prometheus monitoring, with this server's own registry.
	registry := prometheus.NewRegistry()
	registry.MustRegister(
		collectors.NewGoCollector(),
		collectors.NewProcessCollector(collectors.ProcessCollectorOpts{}), //nolint:exhaustruct
	)
	e.Use(echoprometheus.NewMiddlewareWithConfig(echoprometheus.MiddlewareConfig{ //nolint:exhaustruct
		Subsystem:  version.Name,
		Registerer: registry,
	}))
	e.GET("/metrics", echoprometheus.NewHandlerWithConfig(echoprometheus.HandlerConfig{Gatherer: registry})) //nolint:exhaustruct

	// Setup logging
	e.Use(echozap.ZapLogger(zap.L()))

	// Add ready and liveness endpoints
	e.GET("/-/ready", Ready)
	e.GET("/-/live", Live)
	e.GET("/-/started", Started)

	// Add static hosting endpoints
	e.GET("/", Index)

	for prefix, mimeType := range map[string]string{"/css/*": "text/css", "/js/*": "application/javascript"} {
		handler := Static(webAssets, mimeType)
		e.GET(prefix, handler)
		e.HEAD(prefix, handler)
	}

	for _, configFn := range configFns {
		configFn(e)
	}

	return e
}

// Serve serves e on address until ctx is done, then shuts it down gracefully.
// It returns an error if it can't listen or the server fails.
func Serve(ctx context.Context, e *echo.Echo, address string) error {
	logger := zap.L().With(zap.String("subsystem", "server"))

	listener, err := listen("tcp", address)
	if err != nil {
		return errors.Wrap(err, "Server")
	}
	e.Listener = listener
	logger.Info("Listening", zap.String("address", listener.Addr().String()))

	serverErr := make(chan error, 1)
	go func() { serverErr <- e.Start("") }()

	select {
	case err := <-serverErr:
		return errors.Wrap(err, "Server")
	case <-ctx.Done():
	}

	logger.Info("Shutting down")
	shutdownCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), shutdownTimeout)
	defer cancel()
	if err := e.Shutdown(shutdownCtx); err != nil {
		return errors.Wrap(err, "Server shutdown")
	}
	<-serverErr //nolint:errcheck // http.ErrServerClosed, once Shutdown has closed the listener.
	return nil
}
