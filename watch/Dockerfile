# The Pebble SDK with everything its emulator needs to run without a screen
FROM ubuntu:24.04
ENV DEBIAN_FRONTEND=noninteractive
RUN apt-get update && apt-get install -y --no-install-recommends python3 curl ca-certificates nodejs npm \
	libsdl2-2.0-0 libglib2.0-0 libpixman-1-0 zlib1g libsndio7.0 libfdt1 libpng16-16t64 && rm -rf /var/lib/apt/lists/*
COPY --from=ghcr.io/astral-sh/uv:0.14.0 /uv /usr/local/bin/uv
ENV PATH=/root/.local/bin:/usr/local/sbin:/usr/local/bin:/usr/sbin:/usr/bin:/sbin:/bin
RUN uv tool install pebble-tool==5.5.1 && yes | pebble sdk install 4.44
