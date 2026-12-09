package service

import (
	"context"
	"errors"
	"fmt"
	"io"
	"strings"
	"time"

	"cached-api/internal/cache"
	"cached-api/internal/config"
	"cached-api/internal/metrics"
	"cached-api/internal/tokenizer"
	"cached-api/proto"
	"github.com/google/uuid"
	"github.com/sashabaranov/go-openai"
	"github.com/sirupsen/logrus"
)

const primedTokens = 2

type Service struct {
	proto.UnimplementedAnswerServer
	conf      *config.Config
	cache     cache.SemanticCache
	embedder  cache.Embedder
	tokenizer *tokenizer.Client
	logger    *logrus.Logger
	metrics   *metrics.Metrics
}

func New(c *config.Config, backend cache.SemanticCache, embedder cache.Embedder, tokens *tokenizer.Client, logger *logrus.Logger, m *metrics.Metrics) *Service {
	return &Service{conf: c, cache: backend, embedder: embedder, tokenizer: tokens, logger: logger, metrics: m}
}

func (s *Service) AnswerStream(in *proto.AnswerRequest, stream proto.Answer_AnswerStreamServer) error {
	requestID := strings.TrimSpace(in.GetRequestId())
	if requestID == "" {
		requestID = uuid.NewString()
	}
	domain := strings.TrimSpace(in.GetDomain())
	if domain == "" {
		domain = "programming"
	}
	question := strings.TrimSpace(in.GetQuestion())
	semantic := strings.TrimSpace(in.GetSemanticQuery())
	if semantic == "" {
		semantic = question
	}
	if question == "" {
		return s.sendError(stream, requestID, domain, "validate", "EMPTY_QUESTION", "问题不能为空", false)
	}
	fields := logrus.Fields{"request_id": requestID, "domain": domain}

	// 缓存链路任一阶段失败都只记录并降级，不阻断大模型回答。
	if s.conf.SemanticSearch.Enabled {
		start := time.Now()
		vector, err := s.embedder.Embed(stream.Context(), semantic, "query")
		s.observe(fields, "embedding_query", start, err)
		if err == nil {
			start = time.Now()
			match, searchErr := s.cache.Search(stream.Context(), vector)
			s.observe(fields, "vsearch", start, searchErr)
			if searchErr == nil && match.Found {
				s.logger.WithFields(fields).WithFields(logrus.Fields{"stage": "vsearch", "score": match.Score, "accepted": match.Score > s.conf.SemanticSearch.ScoreThreshold}).Info("语义缓存候选")
				if match.Score > s.conf.SemanticSearch.ScoreThreshold {
					start = time.Now()
					answer, found, getErr := s.cache.GetAnswer(stream.Context(), match.Question)
					s.observe(fields, "get", start, getErr)
					if getErr == nil && found {
						prompt, completion := s.estimate(stream.Context(), question, answer)
						if err := s.sendText(stream, answer, proto.AnswerSource_ANSWER_SOURCE_CACHE); err != nil {
							return err
						}
						if err := stream.Send(&proto.AnswerEvent{Type: proto.AnswerEventType_ANSWER_EVENT_TYPE_USAGE, Source: proto.AnswerSource_ANSWER_SOURCE_CACHE,
							Usage: &proto.TokenUsage{PromptTokens: int32(prompt), CompletionTokens: int32(completion), SavedTokens: int32(prompt + completion)}}); err != nil {
							return err
						}
						s.metrics.Requests.WithLabelValues("cache", domain).Inc()
						s.logger.WithFields(fields).WithField("source", "cache").Info("cached-api请求完成")
						return stream.Send(&proto.AnswerEvent{Type: proto.AnswerEventType_ANSWER_EVENT_TYPE_DONE, Source: proto.AnswerSource_ANSWER_SOURCE_CACHE})
					}
				}
			}
		}
	}
	return s.answerFromLLM(stream, requestID, domain, question, semantic, fields)
}

func (s *Service) answerFromLLM(stream proto.Answer_AnswerStreamServer, requestID, domain, question, semanticQuery string, fields logrus.Fields) error {
	req, promptTokens, err := s.buildRequest(stream.Context(), question)
	if err != nil {
		return s.sendError(stream, requestID, domain, "tokenizer", "PROMPT_BUILD_FAILED", err.Error(), true)
	}
	clientConf := openai.DefaultConfig(s.conf.Chat.APIKey)
	clientConf.BaseURL = s.conf.Chat.BaseURL
	client := openai.NewClientWithConfig(clientConf)
	start := time.Now()
	response, err := client.CreateChatCompletionStream(stream.Context(), req)
	if err != nil {
		s.observe(fields, "llm_connect", start, err)
		return s.sendError(stream, requestID, domain, "llm", "LLM_UNAVAILABLE", err.Error(), true)
	}
	defer response.Close()
	first := true
	var answer strings.Builder
	for {
		chunk, recvErr := response.Recv()
		if errors.Is(recvErr, io.EOF) {
			break
		}
		if recvErr != nil {
			s.observe(fields, "llm_stream", start, recvErr)
			return s.sendError(stream, requestID, domain, "llm", "LLM_STREAM_FAILED", recvErr.Error(), true)
		}
		if first {
			s.observe(fields, "llm_first_byte", start, nil)
			first = false
		}
		if len(chunk.Choices) == 0 || chunk.Choices[0].Delta.Content == "" {
			continue
		}
		content := chunk.Choices[0].Delta.Content
		answer.WriteString(content)
		if err := stream.Send(&proto.AnswerEvent{Type: proto.AnswerEventType_ANSWER_EVENT_TYPE_CONTENT, Source: proto.AnswerSource_ANSWER_SOURCE_LLM, Content: content}); err != nil {
			return err
		}
	}
	s.observe(fields, "llm_total", start, nil)
	text := answer.String()
	completionTokens, err := s.tokenizer.Count(stream.Context(), openai.ChatCompletionMessage{Role: openai.ChatMessageRoleAssistant, Content: text}, s.conf.Chat.Model)
	if err != nil {
		return s.sendError(stream, requestID, domain, "tokenizer", "TOKEN_COUNT_FAILED", err.Error(), true)
	}
	if err := stream.Send(&proto.AnswerEvent{Type: proto.AnswerEventType_ANSWER_EVENT_TYPE_USAGE, Source: proto.AnswerSource_ANSWER_SOURCE_LLM,
		Usage: &proto.TokenUsage{PromptTokens: int32(promptTokens), CompletionTokens: int32(completionTokens), TotalTokens: int32(promptTokens + completionTokens)}}); err != nil {
		return err
	}
	s.metrics.Requests.WithLabelValues("llm", domain).Inc()
	// 按已确认方案保留现有的“每次回答启动一个goroutine”写缓存方式。
	s.observe(fields, "set_enqueue", time.Now(), nil)
	go s.save(requestID, domain, question, semanticQuery, text)
	s.logger.WithFields(fields).WithField("source", "llm").Info("cached-api请求完成")
	return stream.Send(&proto.AnswerEvent{Type: proto.AnswerEventType_ANSWER_EVENT_TYPE_DONE, Source: proto.AnswerSource_ANSWER_SOURCE_LLM})
}

func (s *Service) buildRequest(ctx context.Context, question string) (openai.ChatCompletionRequest, int, error) {
	messages := []openai.ChatCompletionMessage{}
	total := primedTokens
	if s.conf.Chat.BotDesc != "" {
		message := openai.ChatCompletionMessage{Role: openai.ChatMessageRoleSystem, Content: s.conf.Chat.BotDesc}
		n, err := s.tokenizer.Count(ctx, message, s.conf.Chat.Model)
		if err != nil {
			return openai.ChatCompletionRequest{}, 0, err
		}
		total += n
		messages = append(messages, message)
	}
	user := openai.ChatCompletionMessage{Role: openai.ChatMessageRoleUser, Content: question}
	n, err := s.tokenizer.Count(ctx, user, s.conf.Chat.Model)
	if err != nil {
		return openai.ChatCompletionRequest{}, 0, err
	}
	total += n
	messages = append(messages, user)
	if total > s.conf.Chat.MaxTokens-s.conf.Chat.MinResponseTokens {
		return openai.ChatCompletionRequest{}, 0, fmt.Errorf("请求消息超限")
	}
	return openai.ChatCompletionRequest{Model: s.conf.Chat.Model, Messages: messages, MaxTokens: s.conf.Chat.MaxTokens - total,
		Temperature: s.conf.Chat.Temperature, TopP: s.conf.Chat.TopP, PresencePenalty: s.conf.Chat.PresencePenalty,
		FrequencyPenalty: s.conf.Chat.FrequencyPenalty, Stream: true}, total, nil
}

func (s *Service) estimate(ctx context.Context, question, answer string) (int, int) {
	_, p, err := s.buildRequest(ctx, question)
	if err != nil {
		return 0, 0
	}
	c, err := s.tokenizer.Count(ctx, openai.ChatCompletionMessage{Role: openai.ChatMessageRoleAssistant, Content: answer}, s.conf.Chat.Model)
	if err != nil {
		return 0, 0
	}
	return p, c
}

func (s *Service) save(requestID, domain, question, semanticQuery, answer string) {
	fields := logrus.Fields{"request_id": requestID, "domain": domain}
	start := time.Now()
	vector, err := s.embedder.Embed(context.Background(), semanticQuery, "document")
	s.observe(fields, "embedding_document", start, err)
	if err != nil {
		return
	}
	start = time.Now()
	err = s.cache.Put(context.Background(), question, answer, vector)
	s.observe(fields, "set", start, err)
}

func (s *Service) sendText(stream proto.Answer_AnswerStreamServer, answer string, source proto.AnswerSource) error {
	for _, r := range answer {
		if err := stream.Send(&proto.AnswerEvent{Type: proto.AnswerEventType_ANSWER_EVENT_TYPE_CONTENT, Source: source, Content: string(r)}); err != nil {
			return err
		}
	}
	return nil
}

func (s *Service) sendError(stream proto.Answer_AnswerStreamServer, requestID, domain, stage, code, message string, retryable bool) error {
	s.metrics.Errors.WithLabelValues(stage).Inc()
	s.metrics.Requests.WithLabelValues("error", domain).Inc()
	s.logger.WithFields(logrus.Fields{"request_id": requestID, "domain": domain, "stage": stage, "code": code}).Error(message)
	if err := stream.Send(&proto.AnswerEvent{Type: proto.AnswerEventType_ANSWER_EVENT_TYPE_ERROR, Source: proto.AnswerSource_ANSWER_SOURCE_NONE,
		Error: &proto.ErrorDetail{Code: code, Message: message, Stage: stage, Retryable: retryable}}); err != nil {
		return err
	}
	return stream.Send(&proto.AnswerEvent{Type: proto.AnswerEventType_ANSWER_EVENT_TYPE_DONE, Source: proto.AnswerSource_ANSWER_SOURCE_NONE})
}

func (s *Service) observe(fields logrus.Fields, stage string, start time.Time, err error) {
	d := time.Since(start)
	s.metrics.Stages.WithLabelValues(stage).Observe(d.Seconds())
	entry := s.logger.WithFields(fields).WithFields(logrus.Fields{"stage": stage, "duration_ms": float64(d.Microseconds()) / 1000})
	if err != nil {
		s.metrics.Errors.WithLabelValues(stage).Inc()
		entry.WithError(err).Error("cached-api阶段失败")
		return
	}
	entry.Info("cached-api阶段完成")
}
