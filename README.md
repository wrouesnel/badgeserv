[![Build and Test](https://github.com/wrouesnel/badgeserv/actions/workflows/integration.yml/badge.svg)](https://github.com/wrouesnel/badgeserv/actions/workflows/integration.yml)
[![Release](https://github.com/wrouesnel/badgeserv/actions/workflows/release.yml/badge.svg)](https://github.com/wrouesnel/badgeserv/actions/workflows/release.yml)
[![Container Build](https://github.com/wrouesnel/badgeserv/actions/workflows/container.yml/badge.svg)](https://github.com/wrouesnel/badgeserv/actions/workflows/container.yml)
[![Coverage Status](https://coveralls.io/repos/github/wrouesnel/badgeserv/badge.svg?branch=main)](https://coveralls.io/github/wrouesnel/badgeserv?branch=main)
[![Go Report Card](https://goreportcard.com/badge/github.com/wrouesnel/badgeserv)](https://goreportcard.com/report/github.com/wrouesnel/badgeserv)

# BadgeServ

No-Nonsense badge generator service. Ideal for on-premises hosting!

## Purpose

BadgeServ is designed to be completely un-opinionated about what sort of data you want to display, but to make displaying
any data easy. It includes no built-in badges or services at all and is intended principally for supporting private
deployments which could benefit from a badge-generator service.

## Usage

This is an entirely stateless service. Run it with:

```shell
docker run -it --rm -p 8080:8080 ghcr.io/wrouesnel/badgeserv
```

And visit http://127.0.0.1:8080 to use it.

### Web UI

The Web UI is the easiest way to make badges - simply enter your parameters, and the badge sample will be generated
in your browser. Copying the image link will allow you to embed it on any other page.

### Swagger UI

All features can be explored from the swagger UI at `/api/v1/ui`

### Static Badges

`GET /api/v1/badge/static?label=Name&message=Value&color=green`

Generate simple badges directly from a URL. The label, message and color are pongo2 templates too (see below).

### Dynamic Badges

`GET /api/v1/badge/dynamic?target=https://my-json-service/this/should/be/encoded/properly&label=This can be Pongo2&message=So can this {{ r.like.with.a.value }}`

Generate dynamic badges from any JSON endpoint using [pongo2](https://github.com/flosch/pongo2) for data
extraction. The target's response is available to the label, message and color templates as `r`.

The target must be an `http` or `https` URL whose response is JSON of at most 1 MiB. An error status from it is
reported as `502 Bad Gateway`. By default the target must resolve to public addresses, as must every redirect it
gives: loopback, private (RFC 1918, ULA), link-local, shared (CGNAT) and other non-public addresses are refused,
so the service can't be used to reach the network it runs in. Start the server with
`--http.allow-private-targets` to allow them, for instance on a private network where every user is trusted.
Predefined badges, which come from the server's own configuration, can always use private targets.

Pongo2 is a Jinja2-like syntax derivative for Go, and is chosen because it provides advanced features like conditions
and text handling. Using this language in badge queries, almost any type of data can be handled. The web UI has a
templating reference with worked examples under the dynamic badge form. For example:

| Template | Renders as |
|---|---|
| `{{ r.build.status\|upper }}` | `PASSING` |
| `{{ r.build.coverage\|floatformat:1 }}%` | `87.5%` |
| `{{ r.tests.passed }}/{{ r.tests.passed + r.tests.failed }}` | `120/123` |
| `{% if r.tests.failed > 0 %}red{% else %}brightgreen{% endif %}` | `red` |

Templates come from whoever requests a badge, so they're limited. They can't read files or other templates
(`include`, `ssi`, `import`, `extends`, `block`), define macros, or loop (`for`, `cycle`, `ifchanged`), and `lorem`
and the padding filters (`ljust`, `rjust`, `center`, `stringformat`) are banned. `floatformat` allows at most 20
decimal places. Each template may be at most 1024 bytes, and so may what it renders.

Badges carry an `ETag`, and a request with a matching `If-None-Match` gets `304 Not Modified`.

#### Proxies

Outbound requests honour the usual `HTTP_PROXY`, `HTTPS_PROXY` and `NO_PROXY` environment variables. If the server
is started with `--http.allow-request-proxy`, a dynamic badge request can also name its own proxy with the `proxy`
parameter (`http://`, `https://`, `socks5://` or `socks5h://`):

`GET /api/v1/badge/dynamic?target=https://service.example.com/status&proxy=socks5://jump-host:1080&message={{ r.status }}`

Request proxies are refused by default, since they let users reach whatever the proxy can. A proxy may be on a
private address; the target must still be public, unless private targets are allowed. Predefined badges can set a
`proxy` in their configuration, which is always used.

### Predefined Badges

`GET /api/v1/badge/predefined/<predefined name>?param1=something&param2=something`

The predefined badge endpoints can be customized and configured when the service is deployed. They are dynamic badges
with a fixed target and templates, which take named parameters. This is a handy solution for surfacing data which
requires authentication tokens to retrieve, since the target URL is never shown to the badge's users: errors in
fetching it are only logged.

Each parameter is escaped for use as one URL path segment or query value before it goes into the target (`/`, `?`,
`#`, `&`, `=` and spaces included), so a parameter can't change the target's host or move it to another path.
Give each part of a path its own parameter.

`GET /api/v1/badge/predefined` lists the configured badges, their parameters and their example URLs as JSON.

Predefined badges are loaded from every `*.yml` and `*.yaml` file in the directory given by `--badge-config-dir`
(`/config/badges` in the container). A file which can't be loaded, or a badge name used in two files, stops the
server from starting. See [examples/sample-badges.yml](examples/sample-badges.yml):

```yaml
predefined_badges:
  product:
    description: Shows a product's name
    parameters:
      id: The product ID
    examples:
      - description: The first product
        parameters:
          id: "1"
      - description: The second product
        parameters:
          id: "2"
    # The target URL is itself a pongo2 template of the parameters.
    target: https://dummyjson.com/products/{{ id }}
    # Optional proxy to fetch the target through.
    # proxy: http://proxy.internal:3128
    label: "{{ r.brand }}"
    message: "{{ r.title }}"
    color: blue
```

## Configuration

Every command line flag can also be set in a configuration file: `badgeserv.yml` (or `.json` or `.toml`) in the
user's configuration directories, or `.badgeserv.yml` in the working or home directory. Set `BADGESERV_CONFIGFILE`
to name the file instead (the container sets it to `/config/app/badgeserv.yml`). Run `badgeserv api --help` for the
full list of flags.

The server also exposes Prometheus metrics on `/metrics`, and health checks on `/-/live`, `/-/ready` and `/-/started`.
`--prefix` moves the API, and its Swagger UI, under a path prefix; the web UI follows it. The server logs to stderr,
and shuts down gracefully on SIGINT or SIGTERM. The exit code is 0 on success, 1 on an error and 80 on a usage error.

## Building

```shell
go run mage.go binary
./badgeserv api
```

The build is [golang-template](https://github.com/wrouesnel/golang-template)'s `magebuild`, imported by
`magefile.go`: `go run mage.go -l` lists the targets. `go run mage.go test` and `go run mage.go lint` are what CI
runs; the tests cover every statement (`go run mage.go coverage`). The API server code in `api/v1/api.gen.go` is generated from `api/v1/openapi.yaml` by
`go run mage.go goGenerate`.

## Acknowledgements

Adapted from original code by [Luzifer/badge-gen](https://github.com/Luzifer/badge-gen).
