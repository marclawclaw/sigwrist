# The bridge with signal-cli, its web page, the watch app and the Android app. Built by ./build.sh
FROM golang:1.27-trixie AS build
WORKDIR /src
COPY bridge/go.mod bridge/go.sum ./
RUN go mod download
COPY bridge/ ./
RUN CGO_ENABLED=1 go build -trimpath -ldflags "-s -w" -o /bridge .

# signal-cli speaks to Signal. The Java version, as the native one is only made for amd64.
FROM debian:trixie-slim AS signal
ARG SIGNAL_CLI=0.14.11 SIGNAL_CLI_SHA256=8653c5eb2b6ca7ba7561a198142b5534b7aa082460e4080afa2968948d969c77
ADD --checksum=sha256:$SIGNAL_CLI_SHA256 https://github.com/AsamK/signal-cli/releases/download/v$SIGNAL_CLI/signal-cli-$SIGNAL_CLI.tar.gz /signal-cli.tar.gz
RUN mkdir /signal-cli && tar -xzf /signal-cli.tar.gz -C /signal-cli --strip-components=1

FROM eclipse-temurin:25-jre
LABEL org.opencontainers.image.source=https://github.com/marclawclaw/signal-pebble org.opencontainers.image.licenses=AGPL-3.0-only
RUN useradd --uid 10001 --no-create-home --home-dir /app bridge && install -d -o bridge -g bridge -m 700 /app/data
COPY --from=signal /signal-cli /opt/signal-cli
COPY --from=build /bridge /app/bridge
COPY dist/signal-pebble.pbw dist/signal-pebble.apk /app/downloads/
COPY LICENSE NOTICE /app/
COPY licenses /app/licenses
ENV SIGNAL_CLI=/opt/signal-cli/bin/signal-cli
WORKDIR /app
USER 10001
VOLUME /app/data
EXPOSE 8080
HEALTHCHECK --interval=30s --start-period=30s CMD ["/app/bridge", "healthcheck"]
CMD ["/app/bridge"]
