# syntax=docker/dockerfile:1

FROM --platform=$BUILDPLATFORM node:22-bookworm-slim AS web-builder
WORKDIR /src/web
ENV PNPM_HOME=/pnpm
ENV PATH=$PNPM_HOME:$PATH
RUN corepack enable && corepack prepare pnpm@12.16.1 --activate
COPY web/package.json web/pnpm-lock.yaml ./
RUN pnpm install --frozen-lockfile
COPY web/ ./
RUN pnpm build

FROM --platform=$BUILDPLATFORM golang:1.27-bookworm AS go-builder
WORKDIR /src
COPY go.mod go.sum ./
RUN go mod download
COPY . .
COPY --from=web-builder /src/web/dist ./web/dist
ARG TARGETOS=linux
ARG TARGETARCH=amd64
ARG VERSION=0.0.1
ARG COMMIT=none
ARG BUILD_DATE=unknown
RUN CGO_ENABLED=0 GOOS=${TARGETOS} GOARCH=${TARGETARCH} go build -trimpath \
    -ldflags "-s -w -X github.com/HinaChono/GitOL/internal/version.Version=${VERSION} -X github.com/HinaChono/GitOL/internal/version.Commit=${COMMIT} -X github.com/HinaChono/GitOL/internal/version.Date=${BUILD_DATE}" \
    -o /out/gitol ./cmd/gitol

FROM debian:trixie-slim AS runtime
RUN apt-get update \
    && apt-get install -y --no-install-recommends git ca-certificates tzdata tini \
    && rm -rf /var/lib/apt/lists/* \
    && useradd --system --uid 10001 --create-home --home-dir /home/gitol gitol \
    && mkdir -p /data /etc/gitol && chown -R gitol:gitol /data /etc/gitol
COPY --from=go-builder /out/gitol /usr/local/bin/gitol
USER gitol
ENV GITOL_DATA_DIR=/data
EXPOSE 7280
VOLUME ["/data"]
ENTRYPOINT ["/usr/bin/tini", "--", "/usr/local/bin/gitol"]
CMD ["serve", "--config", "/data/gitol.toml"]
