# syntax=docker/dockerfile:1
# SPDX-License-Identifier: MPL-2.0

# ---- web: build the PWA (architecture-independent output) -----------------
FROM --platform=$BUILDPLATFORM node:26-alpine AS web
WORKDIR /src/web
COPY web/package.json web/package-lock.json ./
RUN --mount=type=cache,target=/root/.npm npm ci --no-audit --no-fund
COPY web/ ./
COPY api/ /src/api/
RUN npm run build

# ---- go: cross-compile a static binary with the PWA embedded ---------------
FROM --platform=$BUILDPLATFORM golang:1.27-alpine AS go
ARG TARGETOS TARGETARCH
ARG VERSION=dev
WORKDIR /src
COPY go.mod go.sum ./
RUN --mount=type=cache,target=/go/pkg/mod go mod download
COPY api/ api/
COPY cmd/ cmd/
COPY internal/ internal/
COPY seed/ seed/
# Replace the placeholder with the real build output.
RUN rm -rf internal/webui/dist
COPY --from=web /src/web/dist internal/webui/dist
RUN --mount=type=cache,target=/go/pkg/mod --mount=type=cache,target=/root/.cache/go-build \
    CGO_ENABLED=0 GOOS=$TARGETOS GOARCH=$TARGETARCH \
    go build -trimpath -buildvcs=false \
      -ldflags="-s -w -X github.com/RealNerDoe/GoMnom/internal/buildinfo.Version=${VERSION}" \
      -o /out/gomnom ./cmd/gomnom

# ---- runtime ----------------------------------------------------------------
FROM gcr.io/distroless/static-debian13:nonroot
COPY --from=go /out/gomnom /gomnom
# Terms of the bundled data, including the attribution for the BLS (CC BY 4.0).
COPY LICENSE /licenses/LICENSE
COPY seed/LICENSE /licenses/seed-data.txt
USER nonroot:nonroot
ENV GOMNOM_DB_PATH=/data/gomnom.db \
    GOMNOM_LISTEN_ADDR=:8080 \
    GOMNOM_ENV_FILE=/dev/null
EXPOSE 8080
HEALTHCHECK --interval=30s --timeout=5s --start-period=30s --retries=3 CMD ["/gomnom", "healthcheck"]
ENTRYPOINT ["/gomnom"]
CMD ["run"]
