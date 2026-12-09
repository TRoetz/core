# Multi-stage build for Windshift Crew. Mirrors the root Dockerfile (same base
# images, build args and ldflags) but builds ./crew/cmd/crew and the Crew UI.
# Build from the repository root (release: ./crew/release.sh push):
#   docker build -f crew/Dockerfile -t windshift-crew:local .

# Stage 1: Build Crew console UI (frontend/src/crew -> crew/web/dist)
FROM node:24.18.0-alpine@sha256:a0b9bf06e4e6193cf7a0f58816cc935ff8c2a908f81e6f1a95432d679c54fbfd AS frontend-builder

WORKDIR /build/frontend

# Copy package files first for better layer caching
COPY frontend/package*.json frontend/.npmrc ./

# frontend/.npmrc sets ignore-scripts=true; these env vars keep the OpenUI
# telemetry postinstall disabled if scripts are ever re-enabled.
RUN OPENUI_TELEMETRY_DISABLED=1 DO_NOT_TRACK=1 npm ci

ARG VERSION=dev
ARG RELEASE_NAME=""

# vite.crew.config.js writes to ../crew/web/dist, i.e. /build/crew/web/dist
COPY frontend/ ./
RUN mkdir -p /build/crew/web/dist && \
    VITE_APP_VERSION_CODE="${VERSION}" \
    VITE_APP_VERSION_NAME="${RELEASE_NAME}" \
    npm run build:crew

# Stage 2: Build Go binary
FROM golang:1.27.3-alpine@sha256:f2c872bcee949b7be9c490efd02b48a8a2fbf947cdf533f1c58525ec9d8170fd AS builder

# Install build dependencies (no gcc/musl-dev needed - pure Go SQLite driver)
RUN apk add --no-cache git tzdata

# Build-time version metadata (crew/release.sh forwards these via --build-arg).
ARG VERSION=dev
ARG RELEASE_NAME=""
ARG COMMIT=none
ARG BUILD_DATE=unknown

WORKDIR /build

COPY go.mod go.sum ./
COPY . .

# Copy pre-built Crew UI from frontend-builder stage
COPY --from=frontend-builder /build/crew/web/dist ./crew/web/dist

# Same version package and ldflags as the Windshift server; the crew binary
# carries its own crew/vX.Y.Z version.
RUN CGO_ENABLED=0 \
    go build -ldflags "-s -w \
      -X windshift/internal/version.Version=${VERSION#v} \
      -X windshift/internal/version.Commit=${COMMIT} \
      -X windshift/internal/version.Date=${BUILD_DATE} \
      -X 'windshift/internal/version.ReleaseName=${RELEASE_NAME}'" \
    -o crew-bin ./crew/cmd/crew

# Data directory with placeholder so named volumes get correct ownership
RUN mkdir -p /data && touch /data/.keep && chown -R 65534:65534 /data

# Stage 3: Scratch runtime (minimal image)
FROM scratch

COPY --from=builder /etc/ssl/certs/ca-certificates.crt /etc/ssl/certs/
COPY --from=builder /usr/share/zoneinfo /usr/share/zoneinfo
COPY --from=builder /build/crew-bin /crew
COPY --from=builder /build/NOTICE /NOTICE
COPY --from=builder --chown=65534:65534 /data /data

WORKDIR /data

EXPOSE 8090

USER 65534:65534

ENTRYPOINT ["/crew"]
CMD ["serve", "--listen", "0.0.0.0:8090", "-c", "/data/crew.yaml"]