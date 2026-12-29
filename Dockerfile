FROM node:22-alpine AS ui-build
WORKDIR /app
COPY frontend/package*.json ./
RUN npm ci
COPY frontend .
RUN rm -rf build .svelte-kit && npm run build

FROM golang:1.25.11-alpine AS api-build
WORKDIR /app
COPY backend/go.mod backend/go.sum ./
RUN go mod download
COPY backend .
RUN CGO_ENABLED=0 go build -o cryptorum ./cmd/server

FROM debian:trixie-slim AS blood-build
ARG BLOOD_VERSION=0.0.26
RUN apt-get update && \
    DEBIAN_FRONTEND=noninteractive apt-get install -y --no-install-recommends \
    ca-certificates \
    curl \
    git \
    clang \
    lld \
    libc6-dev \
    gzip \
    tar \
    && rm -rf /var/lib/apt/lists/* /var/cache/apt/archives/*
RUN curl -fsSL https://blood-lang.org/install.sh -o /tmp/blood-install.sh && \
    sh /tmp/blood-install.sh --version "$BLOOD_VERSION" --root /opt/blood && \
    rm -f /tmp/blood-install.sh
ENV PATH="/opt/blood/bin:${PATH}"
ENV BLOOD_CPU=generic
WORKDIR /app/tools/cryptorum-media
COPY tools/cryptorum-media/package.blood tools/cryptorum-media/package.lock ./
RUN blood pkg fetch
COPY tools/cryptorum-media/ .
RUN blood check && blood test && blood build -o /app/cryptorum-media
WORKDIR /app/tools/cryptorum-wasm
COPY tools/cryptorum-wasm/ .
RUN blood check && blood test && blood build --target wasm32-unknown-unknown --emit cdylib -o /app/cryptorum_wasm.wasm

FROM debian:trixie-slim
RUN apt-get update && \
    DEBIAN_FRONTEND=noninteractive apt-get install -y --no-install-recommends \
    ca-certificates \
    tzdata \
    wget \
    p7zip-full \
    libarchive-tools \
    poppler-utils \
    && rm -rf /var/lib/apt/lists/* /var/cache/apt/archives/*
WORKDIR /app
COPY --from=ui-build /app/build ./static
COPY --from=blood-build /app/cryptorum_wasm.wasm ./static/wasm/cryptorum_wasm.wasm
COPY --from=api-build /app/cryptorum .
COPY --from=blood-build /app/cryptorum-media /usr/local/bin/cryptorum-media
RUN printf '%s\n' \
    '#!/bin/sh' \
    'set -eu' \
    'if [ "$(id -u)" = "0" ] && [ -n "${PUID:-}" ] && [ -n "${PGID:-}" ]; then' \
    '  mkdir -p /data /bookdrop /tmp/cryptorum-home' \
    '  chown "$PUID:$PGID" /app /data /bookdrop /tmp/cryptorum-home 2>/dev/null || true' \
    '  find /data /bookdrop \( ! -uid "$PUID" -o ! -gid "$PGID" \) -exec chown -h "$PUID:$PGID" {} + 2>/dev/null || true' \
    '  export HOME=/tmp/cryptorum-home' \
    '  export XDG_CONFIG_HOME=/tmp/cryptorum-home/.config' \
    '  export XDG_CACHE_HOME=/tmp/cryptorum-home/.cache' \
    '  exec setpriv --reuid="$PUID" --regid="$PGID" --clear-groups "$@"' \
    'fi' \
    'exec "$@"' \
    > /usr/local/bin/docker-entrypoint.sh && chmod +x /usr/local/bin/docker-entrypoint.sh
EXPOSE 6060
HEALTHCHECK --interval=30s --timeout=5s --start-period=60s --retries=3 \
    CMD wget -qO- http://127.0.0.1:6060/health >/dev/null || exit 1
ENTRYPOINT ["/usr/local/bin/docker-entrypoint.sh"]
CMD ["./cryptorum"]
