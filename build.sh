#!/bin/sh
# Builds the watch app, the Android app and the bridge image. Needs nothing but Docker.
# The first run downloads the Pebble and Android build tools and takes a while.
# "build.sh apps" leaves out the image.
set -eu
cd "$(dirname "$0")"
image=${IMAGE:-signal-pebble}
mkdir -p dist

echo "Watch app ..."
docker build -q -t signal-pebble-watch watch >/dev/null
box=signal-pebble-watch-build
docker rm -f $box >/dev/null 2>&1 || true
docker create --name $box -w /src signal-pebble-watch sh -c 'rm -rf build .lock-waf* && pebble build' >/dev/null
docker cp -q watch/. $box:/src
docker start -a $box >dist/watch.log 2>&1 || { tail -40 dist/watch.log; docker rm -f $box >/dev/null; exit 1; }
docker cp -q $box:/src/build/src.pbw dist/signal-pebble.pbw
docker rm $box >/dev/null

echo "Android app ..."
android/build.sh

[ "${1:-}" != apps ] || exit 0
echo "Bridge ..."
docker build -q -t "$image" .
echo "Done. To run it, set IMAGE=$image in deploy/.env"
