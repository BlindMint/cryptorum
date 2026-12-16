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

FROM debian:bookworm-slim
ARG CALIBRE_URL=https://download.calibre-ebook.com/9.7.0/calibre-9.7.0-x86_64.txz
ARG CALIBRE_TARBALL=calibre-9.7.0-x86_64.txz
RUN apt-get update && \
    DEBIAN_FRONTEND=noninteractive apt-get install -y --no-install-recommends \
    ca-certificates \
    tzdata \
    wget \
    xz-utils \
    p7zip-full \
    libarchive-tools \
    ffmpeg \
    fonts-liberation \
    libegl1 \
    libopengl0 \
    poppler-utils \
    && rm -rf /var/lib/apt/lists/* /var/cache/apt/archives/*
COPY calibre-cache/ /tmp/calibre-cache/
RUN mkdir -p /opt/calibre && \
    if [ -f "/tmp/calibre-cache/$CALIBRE_TARBALL" ]; then \
        cp "/tmp/calibre-cache/$CALIBRE_TARBALL" /tmp/calibre.txz; \
    else \
        wget -O /tmp/calibre.txz "$CALIBRE_URL"; \
    fi && \
    tar -xJf /tmp/calibre.txz -C /opt/calibre && \
    ln -sf "$(find /opt/calibre -type f -name ebook-convert | head -n 1)" /usr/local/bin/ebook-convert && \
    ln -sf "$(find /opt/calibre -type f -name ebook-meta | head -n 1)" /usr/local/bin/ebook-meta && \
    rm -rf /tmp/calibre.txz /tmp/calibre-cache
WORKDIR /app
COPY --from=ui-build /app/build ./static
COPY --from=api-build /app/cryptorum .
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
