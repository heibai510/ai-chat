// remote-smoke验证AI-chat已经把请求转发到cached-api；空问题不会调用真实大模型。
package main

import (
	"context"
	"flag"
	"fmt"
	"os"
	"strings"
	"time"

	"ai-chat-service/proto"
	"google.golang.org/grpc"
	"google.golang.org/grpc/credentials/insecure"
	"google.golang.org/grpc/metadata"
)

func main() {
	address := flag.String("address", "127.0.0.1:50055", "AI-chat地址")
	token := flag.String("token", "", "AI-chat Bearer令牌")
	flag.Parse()
	connection, err := grpc.NewClient(*address, grpc.WithTransportCredentials(insecure.NewCredentials()))
	if err != nil {
		fail(err)
	}
	defer connection.Close()
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	ctx = metadata.NewOutgoingContext(ctx, metadata.Pairs("authorization", "Bearer "+*token))
	_, err = proto.NewChatClient(connection).ChatCompletion(ctx, &proto.ChatCompletionRequest{})
	if err == nil || !strings.Contains(err.Error(), "cached-api[validate/EMPTY_QUESTION]") {
		fail(fmt.Errorf("未观察到AI-chat到cached-api的结构化错误映射: %v", err))
	}
	fmt.Println("REMOTE_SMOKE_OK ai-chat_to_cached-api=true")
}

func fail(err error) { fmt.Fprintln(os.Stderr, err); os.Exit(1) }
