# Builds on the host platform and cross-compiles for the target, so multi-arch
# builds don't run the Go toolchain under emulation. The image is Docker Hub's
# golang, through mirror.gcr.io, as Docker Hub rate-limits CI's anonymous pulls.
# Images are pinned by digest, which Dependabot updates.
FROM --platform=$BUILDPLATFORM mirror.gcr.io/library/golang:1.27@sha256:69a66737734b5ce5a8fd0d5f4a6f2cfa052d4c5771d9617947b0603680551deb AS build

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

FROM gcr.io/distroless/static-debian12:nonroot@sha256:afa5c872c891853ca7fcf1f12c3edb23f7eeef36189728842dd51042ff57f7ab

COPY --from=build /out/ /app/
# Mount an application config file at /config/app/badgeserv.yml and predefined
# badge definitions (*.yml, *.yaml) under /config/badges.
COPY --from=build /config /config

ENV BADGESERV_CONFIGFILE=/config/app/badgeserv.yml

EXPOSE 8080
ENTRYPOINT ["/app/badgeserv"]
CMD ["--logging.format=json", "api", "--badge-config-dir=/config/badges"]
