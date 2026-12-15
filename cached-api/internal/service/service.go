package service

import (
	"context"
	"errors"
	"fmt"
	"io"
	"math"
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
	requestStart := time.Now()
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
	fields := logrus.Fields{"请求ID": requestID, "业务域": domain}
	summary := logrus.Fields{"请求ID": requestID, "业务域": domain}
	defer func() {
		summary["总耗时毫秒"] = millis(time.Since(requestStart))
		s.logger.WithFields(summary).Info("缓存服务耗时汇总")
	}()
	var vector []float32
	var err error

	// 缓存链路任一阶段失败都只记录并降级，不阻断大模型回答。
	if s.conf.SemanticSearch.Enabled {
		start := time.Now()
		vector, err = s.embedder.Embed(stream.Context(), semantic)
		summary[stageName("embedding")+"毫秒"] = s.observe(fields, "embedding", start, err)
		if err == nil {
			start = time.Now()
			result, lookupErr := s.cache.Lookup(stream.Context(), vector)
			summary[stageName("lookup")+"毫秒"] = s.observe(fields, "lookup", start, lookupErr)
			if lookupErr == nil && result.Found {
				s.logger.WithFields(fields).WithFields(logrus.Fields{"阶段": "向量检索", "相似度": result.Score, "阈值": s.conf.SemanticSearch.ScoreThreshold, "是否命中": result.Score > s.conf.SemanticSearch.ScoreThreshold}).Info("语义缓存候选")
				if result.Score > s.conf.SemanticSearch.ScoreThreshold {
					tokenStart := time.Now()
					summary["回答来源"] = "缓存"
					prompt, completion, tokenErr := s.estimate(stream.Context(), question, result.Answer)
					summary[stageName("tokenizer_cache")+"毫秒"] = s.observe(fields, "tokenizer_cache", tokenStart, tokenErr)
					if err := s.sendText(stream, result.Answer, proto.AnswerSource_ANSWER_SOURCE_CACHE); err != nil {
						return err
					}
					if err := stream.Send(&proto.AnswerEvent{Type: proto.AnswerEventType_ANSWER_EVENT_TYPE_USAGE, Source: proto.AnswerSource_ANSWER_SOURCE_CACHE,
						Usage: &proto.TokenUsage{PromptTokens: int32(prompt), CompletionTokens: int32(completion), SavedTokens: int32(prompt + completion)}}); err != nil {
						return err
					}
					s.metrics.Requests.WithLabelValues("cache", domain).Inc()
					s.logger.WithFields(fields).WithField("回答来源", "缓存").Info("cached-api请求完成")
					return stream.Send(&proto.AnswerEvent{Type: proto.AnswerEventType_ANSWER_EVENT_TYPE_DONE, Source: proto.AnswerSource_ANSWER_SOURCE_CACHE})
				}
			}
		}
	}
	summary["调用路径"] = "大模型"
	thinking := s.conf.Chat.ThinkingEnabled
	if in.ThinkingEnabled != nil {
		thinking = in.GetThinkingEnabled()
	}
	summary["深度思考"] = thinking
	return s.answerFromLLM(stream, requestID, domain, question, fields, summary, vector, thinking)
}

func (s *Service) answerFromLLM(stream proto.Answer_AnswerStreamServer, requestID, domain, question string, fields, summary logrus.Fields, vector []float32, thinking bool) error {
	tokenStart := time.Now()
	req, promptTokens, err := s.buildRequest(stream.Context(), question)
	summary[stageName("tokenizer_prompt")+"毫秒"] = s.observe(fields, "tokenizer_prompt", tokenStart, err)
	if err != nil {
		return s.sendError(stream, requestID, domain, "tokenizer", "PROMPT_BUILD_FAILED", err.Error(), true)
	}
	clientConf := openai.DefaultConfig(s.conf.Chat.APIKey)
	clientConf.BaseURL = s.conf.Chat.BaseURL
	start := time.Now()
	trace := newModelTrace(start, s.logger.WithFields(fields))
	if s.conf.Log.SSEProfileEnabled {
		trace.profile = newSSEProfile(start, trace.log)
		defer trace.profile.report()
	}
	clientConf.HTTPClient.Transport = trace
	var stats bodyStats
	defer func() {
		trace.mu.Lock()
		for k, v := range trace.values {
			summary[k] = v
		}
		trace.mu.Unlock()
		for k, v := range stats.fields() {
			summary[k] = v
		}
	}()
	response, err := openDeepSeek(stream.Context(), s.conf, clientConf.HTTPClient, req, thinking)
	if err != nil {
		s.observe(fields, "llm_connect", start, err)
		return s.sendError(stream, requestID, domain, "llm", "LLM_UNAVAILABLE", err.Error(), true)
	}
	defer response.Close()
	first, firstContent := true, true
	var answer strings.Builder
	var usage deepSeekEvent
	var reasoningBytes int
	for {
		chunk, recvErr := response.Recv()
		if errors.Is(recvErr, io.EOF) {
			break
		}
		if recvErr != nil {
			s.observe(fields, "llm_stream", start, recvErr)
			return s.sendError(stream, requestID, domain, "llm", "LLM_STREAM_FAILED", recvErr.Error(), true)
		}
		received := time.Now()
		if chunk.Usage != nil {
			usage.Usage = chunk.Usage
		}
		content := ""
		if len(chunk.Choices) > 0 {
			content = chunk.Choices[0].Delta.Content
		}
		stats.add(content, received)
		if first {
			summary[stageName("llm_first_byte")+"毫秒"] = s.observe(fields, "llm_first_byte", start, nil)
			first = false
		}
		if thinking && len(chunk.Choices) > 0 {
			if r := chunk.Choices[0].Delta.Reasoning; r != "" {
				reasoningBytes += len(r)
				if err := stream.Send(&proto.AnswerEvent{Type: proto.AnswerEventType_ANSWER_EVENT_TYPE_REASONING, Source: proto.AnswerSource_ANSWER_SOURCE_LLM, Content: r}); err != nil {
					return err
				}
			}
		}
		if content == "" {
			continue
		}
		if firstContent {
			summary[stageName("llm_first_content")+"毫秒"] = s.observe(fields, "llm_first_content", start, nil)
			firstContent = false
		}
		answer.WriteString(content)
		if err := stream.Send(&proto.AnswerEvent{Type: proto.AnswerEventType_ANSWER_EVENT_TYPE_CONTENT, Source: proto.AnswerSource_ANSWER_SOURCE_LLM, Content: content}); err != nil {
			return err
		}
	}
	total := time.Since(start)
	summary[stageName("llm_total")+"毫秒"] = s.observe(fields, "llm_total", start, nil)
	s.logger.WithFields(fields).WithFields(stats.fields()).Info("模型正文接收完成")
	text := answer.String()
	if text == "" {
		return s.sendError(stream, requestID, domain, "llm", "EMPTY_RESPONSE", "模型未返回正文", true)
	}
	summary["转发思考字节数"] = reasoningBytes
	completionTokens, totalTokens := 0, 0
	if u := usage.Usage; u != nil && u.Total > 0 {
		promptTokens, completionTokens, totalTokens = u.Prompt, u.Completion, u.Total
		summary["用量来源"] = "模型"
	} else {
		summary["用量来源"] = "本地估算"
		tokenStart = time.Now()
		completionTokens, err = s.tokenizer.Count(stream.Context(), openai.ChatCompletionMessage{Role: openai.ChatMessageRoleAssistant, Content: text}, s.conf.Chat.Model)
		summary[stageName("tokenizer_completion")+"毫秒"] = s.observe(fields, "tokenizer_completion", tokenStart, err)
		if err != nil {
			return s.sendError(stream, requestID, domain, "tokenizer", "TOKEN_COUNT_FAILED", err.Error(), true)
		}
		totalTokens = promptTokens + completionTokens
	}
	summary["回答来源"] = "大模型"
	summary["回答Token数"] = completionTokens
	if total > 0 {
		summary["平均输出Token每秒"] = math.Round(float64(completionTokens)*1000/total.Seconds()) / 1000
	}
	if err := stream.Send(&proto.AnswerEvent{Type: proto.AnswerEventType_ANSWER_EVENT_TYPE_USAGE, Source: proto.AnswerSource_ANSWER_SOURCE_LLM,
		Usage: &proto.TokenUsage{PromptTokens: int32(promptTokens), CompletionTokens: int32(completionTokens), TotalTokens: int32(totalTokens)}}); err != nil {
		return err
	}
	s.metrics.Requests.WithLabelValues("llm", domain).Inc()
	// 复用查询阶段已生成的向量，避免同一请求重复调用 Embedding。
	if len(vector) > 0 {
		s.observe(fields, "set_enqueue", time.Now(), nil)
		go s.save(requestID, domain, question, text, vector)
	}
	s.logger.WithFields(fields).WithField("回答来源", "大模型").Info("cached-api请求完成")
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

func (s *Service) estimate(ctx context.Context, question, answer string) (int, int, error) {
	_, p, err := s.buildRequest(ctx, question)
	if err != nil {
		return 0, 0, err
	}
	c, err := s.tokenizer.Count(ctx, openai.ChatCompletionMessage{Role: openai.ChatMessageRoleAssistant, Content: answer}, s.conf.Chat.Model)
	if err != nil {
		return 0, 0, err
	}
	return p, c, nil
}

func (s *Service) save(requestID, domain, question, answer string, vector []float32) {
	fields := logrus.Fields{"请求ID": requestID, "业务域": domain}
	start := time.Now()
	err := s.cache.Put(context.Background(), question, answer, vector)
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
	s.logger.WithFields(logrus.Fields{"请求ID": requestID, "业务域": domain, "阶段": stageName(stage), "错误码": code}).Error(message)
	if err := stream.Send(&proto.AnswerEvent{Type: proto.AnswerEventType_ANSWER_EVENT_TYPE_ERROR, Source: proto.AnswerSource_ANSWER_SOURCE_NONE,
		Error: &proto.ErrorDetail{Code: code, Message: message, Stage: stage, Retryable: retryable}}); err != nil {
		return err
	}
	return stream.Send(&proto.AnswerEvent{Type: proto.AnswerEventType_ANSWER_EVENT_TYPE_DONE, Source: proto.AnswerSource_ANSWER_SOURCE_NONE})
}

func stageName(stage string) string {
	switch stage {
	case "embedding":
		return "问题向量化"
	case "lookup":
		return "向量检索"
	case "tokenizer_prompt":
		return "提示词构建和Token计算"
	case "tokenizer_cache":
		return "缓存问答Token计算"
	case "tokenizer_completion":
		return "大模型回答Token计算"
	case "llm_first_byte":
		return "大模型首个事件"
	case "llm_first_content":
		return "大模型首段非空正文"
	case "llm_total":
		return "大模型完整响应流"
	case "llm_connect":
		return "大模型连接"
	case "llm_stream":
		return "大模型流式接收"
	case "set":
		return "异步缓存写入"
	case "set_enqueue":
		return "发起异步缓存写入"
	case "validate":
		return "请求校验"
	case "tokenizer":
		return "Token计算"
	case "llm":
		return "大模型调用"
	default:
		return stage
	}
}

func (s *Service) observe(fields logrus.Fields, stage string, start time.Time, err error) float64 {
	d := time.Since(start)
	s.metrics.Stages.WithLabelValues(stage).Observe(d.Seconds())
	entry := s.logger.WithFields(fields).WithFields(logrus.Fields{"阶段": stageName(stage), "耗时毫秒": float64(d.Microseconds()) / 1000})
	if err != nil {
		s.metrics.Errors.WithLabelValues(stage).Inc()
		entry.WithField("错误", err).Error("cached-api阶段失败")
		return millis(d)
	}
	entry.Info("cached-api阶段完成")
	return millis(d)
}
