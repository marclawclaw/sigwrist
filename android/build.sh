#!/bin/sh
# Builds dist/signal-pebble.apk in Docker and runs the unit tests.
# The first run makes a signing key in android/signing. Keep it: phones only accept updates signed with the same key.
set -eu
cd "$(dirname "$0")"
docker build -q -t signal-pebble-android . >/dev/null
box=signal-pebble-android-build
trap 'docker rm -f $box >/dev/null 2>&1 || true' EXIT
docker rm -f $box >/dev/null 2>&1 || true
mkdir -p signing ../dist
[ -f signing/password ] || (umask 077; head -c 24 /dev/urandom | base64 | tr -d '/+=' >signing/password)
version=$(sed -n 's/^  "version": "\(.*\)",/\1/p' ../watch/package.json) # one version for everything
docker create --name $box -e VERSION="$version" ${FAKE_PEBBLE:+-e FAKE_PEBBLE=1} -v signal-pebble-gradle:/root/.gradle signal-pebble-android sh -ec '
	export SIGNING_PASSWORD=$(cat signing/password) SIGNING_KEYSTORE=/src/signing/release.p12
	[ -f signing/release.p12 ] || keytool -genkeypair -keystore signing/release.p12 -storetype PKCS12 -storepass "$SIGNING_PASSWORD" \
		-alias signalpebble -keyalg RSA -keysize 4096 -validity 20000 -dname CN=signal-pebble
	gradle --console=plain -q testDebugUnitTest assembleRelease assembleDebug' >/dev/null
docker cp -q . $box:/src
docker start -a $box
[ -f signing/release.p12 ] || (docker cp -q $box:/src/signing/release.p12 signing/ && chmod 600 signing/release.p12)
docker cp -q $box:/src/app/build/outputs/apk/release/app-release.apk ../dist/signal-pebble.apk
ls -la ../dist/signal-pebble.apk
docker cp -q $box:/src/app/build/outputs/apk/debug/app-debug.apk ../dist/debug.apk
[ -z "${FAKE_PEBBLE:-}" ] || docker cp -q $box:/src/fakepebble/build/outputs/apk/debug/fakepebble-debug.apk ../dist/fakepebble.apk
