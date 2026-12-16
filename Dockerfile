# Builds on the host platform and cross-compiles for the target, so multi-arch
# builds don't run the Go toolchain under emulation.
FROM --platform=$BUILDPLATFORM golang:1.27 AS build

ARG TARGETOS
ARG TARGETARCH

WORKDIR /src
COPY go.mod go.sum ./
RUN go mod download

COPY . .
RUN go run mage.go releaseBin "${TARGETOS}-${TARGETARCH}" \
    && mkdir /out \
    && cp bin/*_"${TARGETOS}-${TARGETARCH}"/* /out/ \
    && mkdir -p /config/app /config/badges

FROM gcr.io/distroless/static-debian12:nonroot

COPY --from=build /out/ /app/
# Mount an application config file at /config/app/badgeserv.yml and predefined
# badge definitions (*.yml, *.yaml) under /config/badges.
COPY --from=build /config /config

ENV BADGESERV_CONFIGFILE=/config/app/badgeserv.yml

EXPOSE 8080
ENTRYPOINT ["/app/badgeserv"]
CMD ["--logging.format=json", "api", "--badge-config-dir=/config/badges"]
