# The bridge with signal-cli, its web page, the watch app and the Android app. Built by ./build.sh
FROM golang:1.27-trixie AS build
WORKDIR /src
COPY bridge/go.mod bridge/go.sum ./
RUN go mod download
COPY bridge/ ./
RUN CGO_ENABLED=1 go build -trimpath -ldflags "-s -w" -o /bridge .

# signal-cli speaks to Signal. Always the Java version: with the native one, messages to others have got stuck without an
# error (seen with 0.14.11), and it is only made for amd64.
FROM debian:trixie-slim AS signal
ARG SIGNAL_CLI=0.14.11 SIGNAL_CLI_SHA256=8653c5eb2b6ca7ba7561a198142b5534b7aa082460e4080afa2968948d969c77
ADD --checksum=sha256:$SIGNAL_CLI_SHA256 https://github.com/AsamK/signal-cli/releases/download/v$SIGNAL_CLI/signal-cli-$SIGNAL_CLI.tar.gz /signal-cli.tar.gz
RUN mkdir /signal-cli && tar -xzf /signal-cli.tar.gz -C /signal-cli --strip-components=1

# signal-cli brings Signal's native library for amd64 only. For arm64, such as a Raspberry Pi, it is built from Signal's
# source, in the version signal-cli wants. On an old Debian, so that it runs with whatever the image below has.
FROM rust:1.98.1-bookworm AS libsignal
COPY --from=signal /signal-cli/lib /signal-cli
RUN mkdir /native; [ "$(uname -m)" = aarch64 ] || exit 0; set -eu; \
	apt-get update; apt-get install -y --no-install-recommends clang libclang-dev cmake make protobuf-compiler libprotobuf-dev git; \
	version=$(basename /signal-cli/libsignal-client-*.jar .jar); \
	git clone -q --depth 1 --branch "v${version#libsignal-client-}" https://github.com/signalapp/libsignal.git /src; cd /src; \
	java/build_jni.sh desktop; \
	strip --strip-unneeded -o /native/libsignal_jni.so java/client/src/main/resources/libsignal_jni_aarch64.so; \
	nm -D --defined-only /native/libsignal_jni.so | grep -q Java_org_signal_libsignal

FROM eclipse-temurin:25-jre
LABEL org.opencontainers.image.source=https://github.com/marclawclaw/signal-pebble org.opencontainers.image.licenses=AGPL-3.0-only
RUN useradd --uid 10001 --no-create-home --home-dir /app bridge && install -d -o bridge -g bridge -m 700 /app/data
COPY --from=signal /signal-cli /opt/signal-cli
COPY --from=libsignal /native/ /usr/lib/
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
