#!/bin/sh
set -eu

SERVICE_DIR=/work/ai-chat-service
BACKEND_PROTO_DIR=/work/ai-chat-backend/services/ai-chat-service/proto

echo "开始检查协议文件..."

if [ ! -f "$SERVICE_DIR/proto/chat.proto" ]; then
    echo "错误：找不到 ai-chat-service/proto/chat.proto"
    exit 1
fi

if [ ! -d "$BACKEND_PROTO_DIR" ]; then
    echo "错误：找不到后端协议目录"
    exit 1
fi

echo "开始生成 ai-chat-service 的 Go gRPC 代码..."

cd "$SERVICE_DIR"

protoc \
    --go_out=. \
    --go_opt=paths=source_relative \
    --go-grpc_out=. \
    --go-grpc_opt=paths=source_relative \
    proto/chat.proto

echo "同步协议和生成代码到 ai-chat-backend..."

cp proto/chat.proto "$BACKEND_PROTO_DIR/chat.proto"
cp proto/chat.pb.go "$BACKEND_PROTO_DIR/chat.pb.go"
cp proto/chat_grpc.pb.go "$BACKEND_PROTO_DIR/chat_grpc.pb.go"

cd /work/cached-api
protoc --go_out=. --go_opt=paths=source_relative \
    --go-grpc_out=. --go-grpc_opt=paths=source_relative proto/answer.proto

echo "Protobuf 代码生成完成"
