// smoke用于部署后做无费用协议检查：空问题不会调用Embedding、KVStore或大模型。
package main

import (
	"context"
	"flag"
	"fmt"
	"io"
	"os"
	"time"

	"cached-api/proto"
	"google.golang.org/grpc"
	"google.golang.org/grpc/credentials/insecure"
	"google.golang.org/grpc/metadata"
)

func main() {
	address := flag.String("address", "127.0.0.1:50056", "cached-api地址")
	token := flag.String("token", "", "Bearer令牌")
	question := flag.String("question", "", "可选真实问题；为空时只验证结构化参数错误")
	flag.Parse()
	connection, err := grpc.NewClient(*address, grpc.WithTransportCredentials(insecure.NewCredentials()))
	if err != nil {
		fail(err)
	}
	defer connection.Close()
	timeout := 3 * time.Second
	if *question != "" {
		timeout = 30 * time.Second
	}
	ctx, cancel := context.WithTimeout(context.Background(), timeout)
	defer cancel()
	ctx = metadata.NewOutgoingContext(ctx, metadata.Pairs("authorization", "Bearer "+*token))
	stream, err := proto.NewAnswerClient(connection).AnswerStream(ctx, &proto.AnswerRequest{RequestId: "smoke", Domain: "programming", Question: *question, SemanticQuery: *question})
	if err != nil {
		fail(err)
	}
	gotError, gotDone := false, false
	contentBytes := 0
	source := proto.AnswerSource_ANSWER_SOURCE_UNSPECIFIED
	var usage *proto.TokenUsage
	for {
		event, recvErr := stream.Recv()
		if recvErr == io.EOF {
			break
		}
		if recvErr != nil {
			fail(recvErr)
		}
		if event.GetType() == proto.AnswerEventType_ANSWER_EVENT_TYPE_ERROR && event.GetError() != nil && event.GetError().Code == "EMPTY_QUESTION" {
			gotError = true
		}
		if event.GetType() == proto.AnswerEventType_ANSWER_EVENT_TYPE_ERROR && *question != "" {
			fail(fmt.Errorf("cached-api错误: stage=%s code=%s message=%s", event.GetError().Stage, event.GetError().Code, event.GetError().Message))
		}
		if event.GetType() == proto.AnswerEventType_ANSWER_EVENT_TYPE_CONTENT {
			contentBytes += len(event.GetContent())
			source = event.GetSource()
		}
		if event.GetType() == proto.AnswerEventType_ANSWER_EVENT_TYPE_USAGE {
			usage = event.GetUsage()
		}
		if event.GetType() == proto.AnswerEventType_ANSWER_EVENT_TYPE_DONE {
			gotDone = true
		}
	}
	if *question != "" {
		if !gotDone || contentBytes == 0 || usage == nil {
			fail(fmt.Errorf("真实请求事件不完整: content_bytes=%d usage=%t done=%t", contentBytes, usage != nil, gotDone))
		}
		fmt.Printf("LIVE_SMOKE_OK source=%s content_bytes=%d total_tokens=%d\n", source.String(), contentBytes, usage.TotalTokens)
		return
	}
	if !gotError || !gotDone {
		fail(fmt.Errorf("结构化事件不完整: error=%t done=%t", gotError, gotDone))
	}
	fmt.Println("SMOKE_OK structured_error=EMPTY_QUESTION done=true")
}

func fail(err error) { fmt.Fprintln(os.Stderr, err); os.Exit(1) }
