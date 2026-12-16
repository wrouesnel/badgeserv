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

//go:generate oapi-codegen -generate types,server,spec -package api -o api.gen.go openapi.yaml

var (
	ErrPredefinedBadgeNotFound = errors.New("Predefined badge name not found")
	ErrProxyNotAllowed         = errors.New("request-specified proxies are disabled on this server")
	ErrProxyScheme             = errors.New("proxy URL scheme must be http, https, socks5 or socks5h")
)

// ApiImpl implements the actual nmap-api.
type apiImpl struct {
	version          string
	badgeService     badges.BadgeService
	minify           *minify.M
	httpClient       *resty.Client
	predefinedBadges *badgeconfig.Config
	allowProxy       bool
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

func (a *apiImpl) generateETag(in []byte) string {
	return fmt.Sprintf("sha256:%x", sha256.Sum256(in))
}

// clientFor returns the HTTP client to fetch a target with: the server's own
// client, or for a request-specified proxy a client which uses it. The cleanup
// function releases the proxy client's connections.
func (a *apiImpl) clientFor(proxy string) (*resty.Client, func(), error) {
	if proxy == "" {
		return a.httpClient, func() {}, nil
	}
	if !a.allowProxy {
		return nil, nil, ErrProxyNotAllowed
	}

	proxyURL, err := url.Parse(proxy)
	if err != nil {
		return nil, nil, errors.Wrap(err, "proxy URL could not be parsed")
	}
	switch proxyURL.Scheme {
	case "http", "https", "socks5", "socks5h":
	default:
		return nil, nil, ErrProxyScheme
	}

	defaultTransport, ok := http.DefaultTransport.(*http.Transport)
	if !ok {
		return nil, nil, errors.New("BUG: http.DefaultTransport is not an *http.Transport")
	}
	transport := defaultTransport.Clone()
	transport.Proxy = http.ProxyURL(proxyURL)

	client := resty.NewWithClient(&http.Client{Transport: transport, Timeout: a.httpClient.GetClient().Timeout})
	client.Header = a.httpClient.Header.Clone()

	return client, transport.CloseIdleConnections, nil
}

func (a *apiImpl) GetBadgeDynamic(ctx echo.Context, params GetBadgeDynamicParams) error {
	target := params.Target

	httpClient, cleanup, err := a.clientFor(lo.FromPtr(params.Proxy))
	if err != nil {
		return ctx.JSON(http.StatusBadRequest, &ClientError{
			Description: "Proxy could not be used",
			Error:       err.Error(),
		})
	}
	defer cleanup()

	a.logger.Debug("Making outbound request", zap.String("target", target), zap.Bool("request_proxy", params.Proxy != nil))
	resp, err := httpClient.NewRequest().Get(target)
	if err != nil {
		a.logger.Debug("Outbound HTTP request failed", zap.Error(err))
		return ctx.JSON(http.StatusBadGateway, &ClientError{
			Description: "Target HTTP request failed",
			Error:       err.Error(),
		})
	}

	responseData, err := DecodeTargetResponse(resp.Body())
	if err != nil {
		return ctx.JSON(http.StatusBadGateway, &ClientError{
			Description: "Response could not be unmarshalled to JSON",
			Error:       err.Error(),
		})
	}

	templateCtx := map[string]interface{}{}
	templateCtx[DynamicBadgeResponseName] = responseData

	return a.getBadge(ctx, GetBadgeStaticParams{
		Label:   params.Label,
		Message: params.Message,
		Color:   params.Color,
	}, templateCtx)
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
			exampleURL := url.URL{Path: fmt.Sprintf("badge/predefined/%s", url.PathEscape(predefinedName))}
			qry := exampleURL.Query()
			for k, v := range example.Parameters {
				qry.Set(k, v)
			}
			exampleURL.RawQuery = qry.Encode()

			examples = append(examples, PredefinedBadgeExample{
				Description: example.Description,
				Url:         exampleURL.String(),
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

func (a *apiImpl) GetBadgePredefinedPredefinedName(ctx echo.Context, predefinedName string, params GetBadgePredefinedPredefinedNameParams) error {
	badgeDef, ok := a.predefinedBadges.PredefinedBadges[predefinedName]
	if !ok {
		return ctx.JSON(http.StatusNotFound, &ClientError{
			Description: "Predefined badge with given name does not exist",
			Error:       ErrPredefinedBadgeNotFound.Error(),
		})
	}

	targetTemplate, err := ParseTextTemplate(badgeDef.Target)
	if err != nil {
		return ctx.JSON(http.StatusInternalServerError, &ClientError{
			Description: "Predefined badge target template failed to parse",
			Error:       err.Error(),
		})
	}

	// This code should handle things for us .. but it doesn't work with the current generator. So instead parse
	// from the URL directly.
	//queryParams := map[string]interface{}{}
	//if params.Params != nil {
	//	if params.Params.AdditionalProperties != nil {
	//		queryParams = params.Params.AdditionalProperties
	//	}
	//}
	queryParams := lo.MapEntries(ctx.Request().URL.Query(), func(queryParamName string, v []string) (string, interface{}) {
		value := ""
		if len(v) > 0 {
			value = v[0]
		}

		return queryParamName, value
	})

	target, err := targetTemplate.Execute(lo.PickByKeys(queryParams, lo.Keys(badgeDef.Parameters)))
	if err != nil {
		return ctx.JSON(http.StatusInternalServerError, &ClientError{
			Description: "Predefined badge target template failed to execute",
			Error:       err.Error(),
		})
	}

	var proxy *string
	if badgeDef.Proxy != "" {
		proxy = &badgeDef.Proxy
	}

	// The predefined badge's proxy comes from the server's configuration, so it
	// is used even if request-specified proxies are disabled.
	predefinedAPI := *a
	predefinedAPI.allowProxy = true

	return predefinedAPI.GetBadgeDynamic(ctx, GetBadgeDynamicParams{
		Target:  target,
		Proxy:   proxy,
		Label:   &badgeDef.Label,
		Message: &badgeDef.Message,
		Color:   &badgeDef.Color,
	})
}

func (a *apiImpl) GetBadgeStatic(ctx echo.Context, params GetBadgeStaticParams) error {
	return a.getBadge(ctx, params, nil)
}

// ParseTextTemplate parses a user-supplied pongo2 template which renders plain
// text: badge text, colors and target URLs. Autoescaping is off, since the
// result is escaped where it is used (the badge SVG escapes its text once).
func ParseTextTemplate(templateString string) (*pongo2.Template, error) {
	// Parse the template alone first, so errors are reported as the user wrote it.
	if _, err := pongo2.FromString(templateString); err != nil {
		return nil, err //nolint:wrapcheck
	}
	tmpl, err := pongo2.FromString("{% autoescape off %}" + templateString + "{% endautoescape %}")
	return tmpl, errors.Wrap(err, "ParseTextTemplate")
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
	result, err := tmpl.Execute(templateCtx)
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

	ctx.Response().Header().Set(httpheaders.Etag, a.generateETag([]byte(svgData)))
	ctx.Response().Header().Set(httpheaders.CacheControl, "no-cache")
	return ctx.Blob(http.StatusOK, "image/svg+xml", minifiedSvg)
}

// Config provides the up-front configuration necessary to launch an API.
type Config struct {
	BadgeService     badges.BadgeService
	HTTPClient       *resty.Client
	PredefinedBadges *badgeconfig.Config
	// AllowRequestProxy permits dynamic badge requests to name a proxy server.
	AllowRequestProxy bool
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
		apiConfig.PredefinedBadges,
		apiConfig.AllowRequestProxy,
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
