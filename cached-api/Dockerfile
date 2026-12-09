FROM quay.io/0voice/golang:1.20 AS builder
RUN go env -w GOPROXY=https://goproxy.cn,direct
WORKDIR /src/cached-api
COPY cached-api/go.mod cached-api/go.sum* ./
RUN go mod download
COPY cached-api/ ./
RUN CGO_ENABLED=0 GOOS=linux GOARCH=amd64 go build -o cached-api ./cmd/server

FROM quay.io/0voice/alpine:3.18
WORKDIR /app
COPY --from=builder /src/cached-api/cached-api ./cached-api
ENTRYPOINT ["./cached-api"]
CMD ["-config", "/app/config.yaml"]
