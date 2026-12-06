# syntax=docker/dockerfile:1

# BuildKit/buildx sets BUILDPLATFORM itself; the default lets the classic
# builder (no buildx installed) build too.
ARG BUILDPLATFORM=linux/amd64

# Base images are pinned to exact digests; Dependabot proposes updates weekly.
FROM --platform=$BUILDPLATFORM golang:1.27-alpine@sha256:70bd7ddea8b6cbe5d6943cde279d6b67feb10cc924fb9100d1d8757c1575b280 AS build
WORKDIR /src
COPY go.mod go.sum ./
RUN go mod download
COPY . .
ARG TARGETOS TARGETARCH
RUN CGO_ENABLED=0 GOOS=$TARGETOS GOARCH=$TARGETARCH \
    go build -trimpath -ldflags="-s -w" -o /out/doorman ./cmd/doorman

FROM alpine:3.24@sha256:f59abe656b692d901e184be3445e084786602108599d2a51d229c0f5a48c71bf
RUN apk add --no-cache su-exec
COPY --from=build /out/doorman /usr/local/bin/doorman
COPY docker/entrypoint.sh /entrypoint.sh
RUN chmod +x /entrypoint.sh

ENV PUID=1000 PGID=1000 TZ=Etc/UTC CONFIG_DIR=/config
VOLUME /config
EXPOSE 8080 8081
HEALTHCHECK --interval=30s --timeout=5s --start-period=10s \
  CMD wget -q -O /dev/null http://127.0.0.1:8080/__doorman/healthz || exit 1
ENTRYPOINT ["/entrypoint.sh"]
