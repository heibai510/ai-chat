package cached_api

import (
	"ai-chat-service/pkg/config"
	"ai-chat-service/services"
	cached_proto "cached-api/proto"
	"context"
	"fmt"
	"strings"

	"google.golang.org/grpc"
	"google.golang.org/grpc/credentials/insecure"
)

type Client struct {
	connection    *grpc.ClientConn
	api           cached_proto.AnswerClient
	accessToken   string
	defaultDomain string
}

func New(conf *config.Config) (*Client, error) {
	if strings.TrimSpace(conf.AnswerProvider.Address) == "" {
		return nil, fmt.Errorf("cached-api address is empty")
	}
	connection, err := grpc.NewClient(conf.AnswerProvider.Address, grpc.WithTransportCredentials(insecure.NewCredentials()))
	if err != nil {
		return nil, err
	}
	return &Client{connection: connection, api: cached_proto.NewAnswerClient(connection), accessToken: conf.AnswerProvider.AccessToken, defaultDomain: conf.AnswerProvider.DefaultDomain}, nil
}

func (c *Client) Close() error { return c.connection.Close() }

func (c *Client) AnswerStream(ctx context.Context, requestID, domain, question, semanticQuery string, thinking *bool) (cached_proto.Answer_AnswerStreamClient, error) {
	if domain == "" {
		domain = c.defaultDomain
	}
	ctx = services.AppendBearerTokenToContext(ctx, c.accessToken)
	return c.api.AnswerStream(ctx, &cached_proto.AnswerRequest{RequestId: requestID, Domain: domain, Question: question, SemanticQuery: semanticQuery, ThinkingEnabled: thinking})
}
