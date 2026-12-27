# SPDX-License-Identifier: AGPL-3.0-only

# The release number for the image label. It must be the same as in the file VERSION; the build checks it.
ARG FINDIFF_VERSION=1.2.1

# --- frontend build ---
FROM node:26-alpine AS frontend-build
WORKDIR /app/frontend
COPY frontend/package.json frontend/package-lock.json ./
RUN npm ci
COPY frontend/ ./
RUN npm run build

# --- backend build ---
FROM golang:1.27-alpine AS backend-build
WORKDIR /app/backend
COPY backend/go.mod backend/go.sum ./
RUN go mod download
COPY backend/ ./
COPY VERSION /VERSION
ARG FINDIFF_VERSION
RUN test "$(cat /VERSION)" = "$FINDIFF_VERSION" || { echo "FINDIFF_VERSION in the Dockerfile ($FINDIFF_VERSION) and the file VERSION ($(cat /VERSION)) differ"; exit 1; }
COPY --from=frontend-build /app/frontend/dist ./internal/webui/dist
RUN CGO_ENABLED=0 go build -ldflags "-X github.com/networkini/findiff/backend/internal/version.Version=$(cat /VERSION)" -o /findiff ./cmd/findiff

# --- runtime ---
FROM alpine:3.24
ARG FINDIFF_VERSION
LABEL org.opencontainers.image.title="FinDiff" \
      org.opencontainers.image.description="Self-hosted, read-only observability for the database tables that quietly run your financial products." \
      org.opencontainers.image.version="${FINDIFF_VERSION}" \
      org.opencontainers.image.licenses="AGPL-3.0-only" \
      org.opencontainers.image.source="https://github.com/NETWORKINI/FinDiff" \
      org.opencontainers.image.url="https://findiff.fr" \
      org.opencontainers.image.documentation="https://findiff.fr/docs.html" \
      org.opencontainers.image.authors="Oubaid Hlaimi"
RUN apk add --no-cache ca-certificates su-exec \
 && adduser -D -u 10001 findiff \
 && mkdir /data && chown findiff:findiff /data
COPY --from=backend-build /findiff /usr/local/bin/findiff
COPY docker-entrypoint.sh /usr/local/bin/docker-entrypoint.sh
COPY LICENSE THIRD_PARTY_LICENSES /usr/share/licenses/findiff/
# The server itself never runs as root: the process holds database credentials and dump files. The entrypoint
# starts as root only to repair the ownership of /data (volumes made by older, root-run images) and then
# drops to the findiff user (uid 10001). With `docker run --user 10001`, nothing needs fixing and nothing is dropped.
VOLUME ["/data"]
ENV FINDIFF_DATA_DIR=/data
ENV FINDIFF_PORT=8080
EXPOSE 8080
HEALTHCHECK --interval=30s --timeout=3s --start-period=10s --retries=3 \
  CMD wget -q -O /dev/null http://127.0.0.1:${FINDIFF_PORT:-8080}/api/livez || exit 1
ENTRYPOINT ["/usr/local/bin/docker-entrypoint.sh"]
