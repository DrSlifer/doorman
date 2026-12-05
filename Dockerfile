# syntax=docker/dockerfile:1

# BuildKit/buildx sets BUILDPLATFORM itself; the default lets the classic
# builder (no buildx installed) build too.
ARG BUILDPLATFORM=linux/amd64

FROM --platform=$BUILDPLATFORM golang:1.27-alpine AS build
WORKDIR /src
COPY go.mod go.sum ./
RUN go mod download
COPY . .
ARG TARGETOS TARGETARCH
RUN CGO_ENABLED=0 GOOS=$TARGETOS GOARCH=$TARGETARCH \
    go build -trimpath -ldflags="-s -w" -o /out/doorman ./cmd/doorman

FROM alpine:3.23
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
