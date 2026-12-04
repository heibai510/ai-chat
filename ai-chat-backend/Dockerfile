# 前端编译阶段：生成由 backend 对外提供的静态页面。
FROM quay.io/0voice/node:lts-alpine AS frontend-builder

# pnpm-lock.yaml 使用 lockfileVersion 6，固定 pnpm 8 保证依赖解析一致。
RUN npm install -g pnpm@8.15.9

WORKDIR /src/ai-chat-web

# 先复制依赖清单，前端源码变化时可以复用依赖安装缓存。
COPY ai-chat-web/package.json ai-chat-web/pnpm-lock.yaml ./
RUN pnpm install --frozen-lockfile

COPY ai-chat-web/ ./
RUN pnpm run build-only


# Go 后端编译阶段。
FROM quay.io/0voice/golang:1.20 AS backend-builder

RUN go env -w GOPROXY=https://goproxy.cn,direct

WORKDIR /src/ai-chat-backend

# 先下载 Go 依赖，业务源码变化时可以复用模块缓存。
COPY ai-chat-backend/go.mod ai-chat-backend/go.sum ./
RUN go mod download

COPY ai-chat-backend/ ./
RUN CGO_ENABLED=0 GOOS=linux GOARCH=amd64 \
    go build -o ai-chat-backend cmd/*.go


# 最终运行阶段：只保留 backend、配置和前端静态文件。
FROM quay.io/0voice/alpine:3.18 AS runtime

COPY ai-chat-backend/curl-amd64 /usr/bin/curl
RUN chmod +x /usr/bin/curl

WORKDIR /app

# Compose 运行时会使用只读卷覆盖该默认配置。
COPY ai-chat-backend/dev.config.yaml /app/config.yaml
COPY --from=frontend-builder /src/ai-chat-web/dist/ /app/www/
COPY --from=backend-builder /src/ai-chat-backend/ai-chat-backend /app/ai-chat-backend

ENTRYPOINT ["/app/ai-chat-backend"]
CMD ["--config=/app/config.yaml"]
