package main

import (
	chat_context "ai-chat-service/chat-server/chat-context"
	metrics_app "ai-chat-service/chat-server/metrics-app"
	metrics_bus "ai-chat-service/chat-server/metrics-bus"
	"ai-chat-service/chat-server/server"
	vector_data "ai-chat-service/chat-server/vector-data"
	"ai-chat-service/interceptor"
	"ai-chat-service/pkg/config"
	"ai-chat-service/pkg/log"
	"ai-chat-service/proto"
	cached_api "ai-chat-service/services/cached-api"
	"flag"
	"fmt"
	"github.com/prometheus/client_golang/prometheus"
	"github.com/prometheus/client_golang/prometheus/collectors"
	"github.com/prometheus/client_golang/prometheus/promhttp"
	"google.golang.org/grpc"
	"google.golang.org/grpc/health"
	"google.golang.org/grpc/health/grpc_health_v1"
	"net/http"
	"strings"

	"net"
)

var (
	configFile = flag.String("config", "config.yaml", "")
)

func main() {
	flag.Parse()
	registry := prometheus.NewRegistry()
	registry.MustRegister(collectors.NewGoCollector(), collectors.NewProcessCollector(collectors.ProcessCollectorOpts{}))
	busMetrics := metrics_bus.NewBusMetrics(registry)

	http.Handle("/metrics", promhttp.HandlerFor(registry, promhttp.HandlerOpts{}))
	go http.ListenAndServe(":8080", nil)

	//初始化配置文件
	config.InitConfig(*configFile)
	cnf := config.GetConfig()
	//初始化日志
	log.SetLevel(cnf.Log.Level)
	log.SetOutput(log.GetRotateWriter(cnf.Log.LogPath))
	log.SetPrintCaller(true)

	logger := log.NewLogger()
	logger.SetLevel(cnf.Log.Level)
	logger.SetOutput(log.GetRotateWriter(cnf.Log.LogPath))
	logger.SetPrintCaller(true)

	providerType := strings.ToLower(strings.TrimSpace(cnf.AnswerProvider.Type))
	if providerType == "" {
		providerType = "legacy"
	}
	var vectorData vector_data.IChatRecordsData
	var answerClient *cached_api.Client
	if providerType == "remote" {
		var clientErr error
		answerClient, clientErr = cached_api.New(cnf)
		if clientErr != nil {
			log.Fatal(clientErr)
		}
		defer answerClient.Close()
	} else if providerType == "legacy" {
		// 旧链路仍可手动选择，但remote模式不再初始化AI进程内的KVStore连接池。
		if err := chat_context.InitContextCache(cnf); err != nil {
			log.Fatal(err)
		}
		vectorData = vector_data.NewChatRecordsData(cnf, chat_context.GetReadKVStorePool())
	} else {
		log.Fatal(fmt.Sprintf("未知answer_provider.type=%s，只支持remote或legacy", providerType))
	}

	lis, err := net.Listen("tcp", fmt.Sprintf("%s:%d", cnf.Server.IP, cnf.Server.Port))
	if err != nil {
		log.Fatal(err)
	}
	s := grpc.NewServer(grpc.UnaryInterceptor(interceptor.UnaryAuthInterceptor), grpc.StreamInterceptor(metrics_app.NewStreamMiddleware(registry).WrapHandler()))

	service := server.NewChatService(
		vectorData,
		cnf,
		logger,
		busMetrics,
		answerClient,
	)

	proto.RegisterChatServer(s, service)

	healthCheckSrv := health.NewServer()
	grpc_health_v1.RegisterHealthServer(s, healthCheckSrv)

	if err = s.Serve(lis); err != nil {
		log.Fatal(err)
	}
}
