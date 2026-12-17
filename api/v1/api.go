package api

import (
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"math"
	"net/http"
	"net/url"
	"sort"
	"strings"
	"time"

	"go.uber.org/zap"

	"github.com/flosch/pongo2/v6"
	"github.com/go-resty/resty/v2"
	"github.com/labstack/echo/v4"
	"github.com/pkg/errors"
	"github.com/samber/lo"
	"github.com/tdewolff/minify/v2"
	"github.com/tdewolff/minify/v2/svg"
	"github.com/wrouesnel/badgeserv/pkg/badges"
	"github.com/wrouesnel/badgeserv/pkg/server/badgeconfig"
	"github.com/wrouesnel/badgeserv/version"
	"go.withmatt.com/httpheaders"
)

//go:generate oapi-codegen -generate types,server -package api -o api.gen.go openapi.yaml

var (
	ErrPredefinedBadgeNotFound = errors.New("Predefined badge name not found")
	ErrProxyNotAllowed         = errors.New("request-specified proxies are disabled on this server")
	ErrProxyScheme             = errors.New("proxy must be an http, https, socks5 or socks5h URL")
)

// ApiImpl implements the actual nmap-api.
type apiImpl struct {
	version          string
	badgeService     badges.BadgeService
	minify           *minify.M
	httpClient       *resty.Client
	baseTransport    *http.Transport
	predefinedBadges *badgeconfig.Config
	allowProxy       bool
	allowPrivate     bool
	logger           *zap.Logger
}

const DynamicBadgeResponseName = "r"

// DecodeTargetResponse decodes a dynamic badge target's JSON response for
// templating. JSON numbers which are whole are decoded as integers rather than
// floats, so they render as "120" rather than "120.000000".
func DecodeTargetResponse(body []byte) (interface{}, error) {
	var responseData interface{}
	if err := json.Unmarshal(body, &responseData); err != nil {
		return nil, errors.Wrap(err, "DecodeTargetResponse")
	}
	return integralNumbers(responseData), nil
}

// integralNumbers replaces whole float64 values in decoded JSON with int64s.
func integralNumbers(value interface{}) interface{} {
	switch typed := value.(type) {
	case float64:
		if typed == math.Trunc(typed) && math.Abs(typed) < 1<<53 {
			return int64(typed)
		}
		return typed
	case map[string]interface{}:
		for k, v := range typed {
			typed[k] = integralNumbers(v)
		}
		return typed
	case []interface{}:
		for i, v := range typed {
			typed[i] = integralNumbers(v)
		}
		return typed
	default:
		return value
	}
}

// generateETag returns a strong entity tag for a response body.
func generateETag(in []byte) string {
	return fmt.Sprintf("\"sha256-%x\"", sha256.Sum256(in))
}

// etagMatches reports whether an If-None-Match header matches etag.
func etagMatches(ifNoneMatch string, etag string) bool {
	for _, candidate := range strings.Split(ifNoneMatch, ",") {
		candidate = strings.TrimPrefix(strings.TrimSpace(candidate), "W/")
		if candidate == etag || candidate == "*" {
			return true
		}
	}
	return false
}

func (a *apiImpl) GetBadgeDynamic(ctx echo.Context, params GetBadgeDynamicParams) error {
	proxy := lo.FromPtr(params.Proxy)
	if proxy != "" && !a.allowProxy {
		return ctx.JSON(http.StatusBadRequest, &ClientError{
			Description: "Proxy could not be used",
			Error:       ErrProxyNotAllowed.Error(),
		})
	}

	return a.dynamicBadge(ctx, params.Target, proxy, !a.allowPrivate, true, GetBadgeStaticParams{
		Label:   params.Label,
		Message: params.Message,
		Color:   params.Color,
	})
}

// dynamicBadge fetches target, through proxy if it isn't empty, and renders a
// badge from the response. If publicOnly, only public addresses can be
// fetched. If showErrors, fetch errors are returned to the client; otherwise
// they're only logged, since they would show the target.
func (a *apiImpl) dynamicBadge(ctx echo.Context, target string, proxy string, publicOnly bool, showErrors bool, templates GetBadgeStaticParams) error {
	a.logger.Debug("Making outbound request", zap.String("target", target), zap.Bool("proxy", proxy != ""))
	body, err := a.fetchTarget(ctx.Request().Context(), target, proxy, publicOnly)
	if err == nil {
		var responseData interface{}
		if responseData, err = DecodeTargetResponse(body); err == nil {
			return a.getBadge(ctx, templates, pongo2.Context{DynamicBadgeResponseName: responseData})
		}
	}

	a.logger.Info("Dynamic badge target failed", zap.Error(err), zap.Bool("predefined", !showErrors))
	clientErr := &ClientError{Description: "Target could not be fetched or decoded", Error: "see the server log"}
	status := http.StatusBadGateway
	if showErrors {
		clientErr.Error = err.Error()
		if errors.Is(err, ErrTargetScheme) || errors.Is(err, ErrProxyScheme) {
			status = http.StatusBadRequest
		}
	}
	return ctx.JSON(status, clientErr)
}

// PredefinedBadgeList returns the predefined badges, sorted by name, with their
// parameters sorted by name and their example URLs relative to the API root.
func PredefinedBadgeList(predefinedBadgeConfig *badgeconfig.Config) []PredefinedBadgeDesc {
	predefinedBadges := []PredefinedBadgeDesc{}
	if predefinedBadgeConfig == nil {
		return predefinedBadges
	}

	for predefinedName, predefinedDesc := range predefinedBadgeConfig.PredefinedBadges {
		examples := []PredefinedBadgeExample{}
		for _, example := range predefinedDesc.Examples {
			qry := url.Values{}
			for k, v := range example.Parameters {
				qry.Set(k, v)
			}
			exampleURL := "badge/predefined/" + url.PathEscape(predefinedName)
			if len(qry) > 0 {
				exampleURL += "?" + qry.Encode()
			}

			examples = append(examples, PredefinedBadgeExample{
				Description: example.Description,
				Url:         exampleURL,
			})
		}

		parameters := lo.MapToSlice(predefinedDesc.Parameters, func(k string, v string) ParameterDesc {
			return ParameterDesc{Name: k, Description: v}
		})
		sort.Slice(parameters, func(i, j int) bool {
			return strings.Compare(parameters[i].Name, parameters[j].Name) < 0
		})

		predefinedBadges = append(predefinedBadges, PredefinedBadgeDesc{
			Name:        predefinedName,
			Description: predefinedDesc.Description,
			Parameters:  parameters,
			Examples:    examples,
		})
	}

	sort.Slice(predefinedBadges, func(i, j int) bool {
		return strings.Compare(predefinedBadges[i].Name, predefinedBadges[j].Name) < 0
	})

	return predefinedBadges
}

func (a *apiImpl) GetBadgePredefined(ctx echo.Context) error {
	ctx.Response().Header().Set(httpheaders.CacheControl, "no-cache")
	return ctx.JSON(http.StatusOK, PredefinedBadgeList(a.predefinedBadges))
}

func (a *apiImpl) GetBadgePredefinedPredefinedName(ctx echo.Context, predefinedName string) error {
	badgeDef, ok := a.predefinedBadges.PredefinedBadges[predefinedName]
	if !ok {
		return ctx.JSON(http.StatusNotFound, &ClientError{
			Description: "Predefined badge with given name does not exist",
			Error:       ErrPredefinedBadgeNotFound.Error(),
		})
	}

	targetTemplate, err := ParseTextTemplate(badgeDef.Target)
	if err != nil {
		a.logger.Error("Predefined badge target template failed to parse", zap.String("badge", predefinedName), zap.Error(err))
		return ctx.JSON(http.StatusInternalServerError, &ClientError{
			Description: "Predefined badge target template failed to parse",
			Error:       "see the server log",
		})
	}

	// The badge's parameters, from the query string, escaped to be used as a
	// URL path segment or query value: they can't change the target's host,
	// path or query beyond their own place in it.
	queryParams := ctx.QueryParams()
	targetParams := pongo2.Context{}
	for name := range badgeDef.Parameters {
		targetParams[name] = strings.ReplaceAll(url.QueryEscape(queryParams.Get(name)), "+", "%20")
	}

	target, err := executeTextTemplate(targetTemplate, targetParams)
	if err != nil {
		// The error could quote the target.
		a.logger.Info("Predefined badge target template failed to execute", zap.String("badge", predefinedName), zap.Error(err))
		return ctx.JSON(http.StatusBadRequest, &ClientError{
			Description: "Predefined badge target template failed to execute",
			Error:       "see the server log",
		})
	}

	// The badge comes from the server's configuration, so its target can be
	// any address and its proxy is used even if request proxies are disabled.
	return a.dynamicBadge(ctx, target, badgeDef.Proxy, false, false, GetBadgeStaticParams{
		Label:   &badgeDef.Label,
		Message: &badgeDef.Message,
		Color:   &badgeDef.Color,
	})
}

func (a *apiImpl) GetBadgeStatic(ctx echo.Context, params GetBadgeStaticParams) error {
	return a.getBadge(ctx, params, nil)
}

// renderTemplate parses and executes one of a badge's templates. A failure is
// returned as the ClientError to respond with.
func renderTemplate(paramName string, templateString string, templateCtx pongo2.Context) (string, *ClientError) {
	tmpl, err := ParseTextTemplate(templateString)
	if err != nil {
		return "", &ClientError{
			Description: fmt.Sprintf("%s template is invalid", paramName),
			Error:       err.Error(),
		}
	}
	result, err := executeTextTemplate(tmpl, templateCtx)
	if err != nil {
		return "", &ClientError{
			Description: fmt.Sprintf("%s template execution failed", paramName),
			Error:       err.Error(),
		}
	}
	return result, nil
}

func (a *apiImpl) getBadge(ctx echo.Context, params GetBadgeStaticParams, templateCtx pongo2.Context) error {
	if templateCtx == nil {
		templateCtx = pongo2.Context{}
	}

	rendered := map[string]string{}
	for _, field := range []struct {
		name     string
		template *string
	}{{"Label", params.Label}, {"Message", params.Message}, {"Color", params.Color}} {
		result, clientErr := renderTemplate(field.name, lo.FromPtr(field.template), templateCtx)
		if clientErr != nil {
			return ctx.JSON(http.StatusBadRequest, clientErr)
		}
		rendered[field.name] = result
	}

	// Create the badge
	badge, err := a.badgeService.CreateBadge(badges.BadgeDesc{
		Title: rendered["Label"],
		Text:  rendered["Message"],
		Color: rendered["Color"],
	})
	if err != nil {
		return ctx.JSON(http.StatusInternalServerError, &ClientError{
			Description: "Badge generation failed",
			Error:       err.Error(),
		})
	}

	// Do the SVG response
	return a.svgResponse(ctx, badge)
}

func (a *apiImpl) svgResponse(ctx echo.Context, svgData string) error {
	minifiedSvg, err := a.minify.Bytes("image/svg+xml", []byte(svgData))
	if err != nil {
		return ctx.JSON(http.StatusInternalServerError, &ClientError{
			Description: "Badge minification failed",
			Error:       err.Error(),
		})
	}

	etag := generateETag(minifiedSvg)
	ctx.Response().Header().Set(httpheaders.Etag, etag)
	ctx.Response().Header().Set(httpheaders.CacheControl, "no-cache")
	if etagMatches(ctx.Request().Header.Get(httpheaders.IfNoneMatch), etag) {
		return ctx.NoContent(http.StatusNotModified)
	}
	return ctx.Blob(http.StatusOK, "image/svg+xml", minifiedSvg)
}

// newBaseTransport returns a transport like http.DefaultTransport, which
// target requests start from.
//
//nolint:mnd
func newBaseTransport() *http.Transport {
	return &http.Transport{ //nolint:exhaustruct
		Proxy:                 http.ProxyFromEnvironment,
		ForceAttemptHTTP2:     true,
		MaxIdleConns:          100,
		IdleConnTimeout:       90 * time.Second,
		TLSHandshakeTimeout:   10 * time.Second,
		ExpectContinueTimeout: time.Second,
	}
}

// Config provides the up-front configuration necessary to launch an API.
type Config struct {
	BadgeService     badges.BadgeService
	HTTPClient       *resty.Client
	PredefinedBadges *badgeconfig.Config
	// AllowRequestProxy permits dynamic badge requests to name a proxy server.
	AllowRequestProxy bool
	// AllowPrivateTargets permits dynamic badge requests to fetch from
	// loopback, private and other non-public addresses.
	AllowPrivateTargets bool
}

// NewAPI returns the API server instance and the version prefix.
func NewAPI(apiConfig *Config) (ServerInterface, string) {
	if apiConfig.BadgeService == nil {
		return nil, "err"
	}

	minifier := minify.New()
	minifier.AddFunc("image/svg+xml", svg.Minify)

	const apiVersion = "v1"

	return &apiImpl{
		version.Version,
		apiConfig.BadgeService,
		minifier,
		apiConfig.HTTPClient,
		newBaseTransport(),
		apiConfig.PredefinedBadges,
		apiConfig.AllowRequestProxy,
		apiConfig.AllowPrivateTargets,
		zap.L().With(zap.String("app_version", version.Version), zap.String("api_version", apiVersion)),
	}, apiVersion
}

// GetOpenapiYaml implements returning the openapi.yaml file.
func (a *apiImpl) GetOpenapiYaml(ctx echo.Context) error {
	header := ctx.Response().Header()
	header.Set(httpheaders.ContentDisposition, "inline; filename=\"openapi.yaml\"")
	return ctx.Blob(http.StatusOK, "application/yaml;text/plain", OpenAPISpec)
}

func (a *apiImpl) GetPing(ctx echo.Context) error {
	now := time.Now()
	status := PingResponseStatus("ok")
	return ctx.JSON(http.StatusOK, &PingResponse{
		RespondedAt: &now,
		Status:      &status,
		Version:     &a.version,
	})
}
