# web、Go 后端、沙箱控制面各自构建；默认目标 runner 只是 Go 后端。

ARG NODE_IMAGE=docker.m.daocloud.io/library/node:24.18.0-bookworm-slim
ARG GO_IMAGE=docker.m.daocloud.io/library/golang:1.26-bookworm
ARG BACKEND_RUNTIME_IMAGE=localhost/chat-lite/backend-runtime:2026-11-17-v1
ARG DEBIAN_IMAGE=docker.m.daocloud.io/library/debian:bookworm-slim

########## web ##########
FROM ${NODE_IMAGE} AS web
WORKDIR /app
ARG NODE_HEAP_MB=512

ENV JOBS=1 \
    MAKEFLAGS=-j1 \
    npm_config_maxsockets=3 \
    npm_config_fund=false \
    npm_config_audit=false \
    NODE_OPTIONS=--max-old-space-size=${NODE_HEAP_MB}

ARG VITE_STREAM_MARKDOWN_INTERVAL_MS=80
ENV VITE_STREAM_MARKDOWN_INTERVAL_MS=$VITE_STREAM_MARKDOWN_INTERVAL_MS

COPY package.json package-lock.json ./
RUN npm ci --no-audit --no-fund --registry=https://registry.npmmirror.com --replace-registry-host=always \
    || npm ci --no-audit --no-fund --registry=https://registry.npmjs.org --replace-registry-host=always

COPY . .
RUN npm run build:web

########## shared Go build environment ##########
FROM ${GO_IMAGE} AS compile
WORKDIR /src
ARG GO_MEM_LIMIT_MB=384
ENV GOPROXY=https://mirrors.aliyun.com/goproxy/,direct \
    GOSUMDB=sum.golang.org \
    GOMAXPROCS=1 \
    GOGC=50 \
    GOMEMLIMIT=${GO_MEM_LIMIT_MB}MiB \
    CGO_ENABLED=0

COPY go/go.mod go/go.sum ./
RUN --mount=type=cache,target=/go/pkg/mod,sharing=locked \
    --mount=type=cache,target=/root/.cache/go-build,sharing=locked \
    go env -w GOMODCACHE=/go/pkg/mod GOCACHE=/root/.cache/go-build \
    && (go mod download || GOPROXY=https://goproxy.io,direct go mod download || GOPROXY=https://proxy.golang.org,direct go mod download)
COPY go/ ./

FROM compile AS app-compile
RUN --mount=type=cache,target=/go/pkg/mod,sharing=locked \
    --mount=type=cache,target=/root/.cache/go-build,sharing=locked \
    go build -p 1 -trimpath -ldflags="-s -w" -o /out/chat-lite ./cmd/server

FROM compile AS sandbox-compile
RUN --mount=type=cache,target=/go/pkg/mod,sharing=locked \
    --mount=type=cache,target=/root/.cache/go-build,sharing=locked \
    go build -p 1 -trimpath -ldflags="-s -w" -o /out/sandbox-broker ./cmd/sandbox-broker \
 && go build -p 1 -trimpath -ldflags="-s -w" -o /out/sandbox-gateway ./cmd/sandbox-gateway

FROM ${DEBIAN_IMAGE} AS sandbox-control
WORKDIR /app
COPY --from=sandbox-compile /etc/ssl/certs/ca-certificates.crt /etc/ssl/certs/ca-certificates.crt
COPY --from=sandbox-compile /out/sandbox-broker /out/sandbox-gateway /app/

########## runner ##########
FROM ${BACKEND_RUNTIME_IMAGE} AS runner
WORKDIR /app
ENV NODE_ENV=production
COPY --from=app-compile /out/chat-lite /app/chat-lite
COPY go/schema.sql /app/schema.sql
COPY go/config /app/config
EXPOSE 3000
CMD ["/app/chat-lite"]
