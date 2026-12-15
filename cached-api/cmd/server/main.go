package main

import (
	"flag"
	"fmt"
	"net"
	"net/http"
	"os"

	"cached-api/internal/auth"
	"cached-api/internal/cache"
	"cached-api/internal/config"
	"cached-api/internal/metrics"
	"cached-api/internal/service"
	"cached-api/internal/tokenizer"
	"cached-api/proto"
	"github.com/prometheus/client_golang/prometheus"
	"github.com/prometheus/client_golang/prometheus/collectors"
	"github.com/prometheus/client_golang/prometheus/promhttp"
	"github.com/sirupsen/logrus"
	"google.golang.org/grpc"
	"google.golang.org/grpc/health"
	"google.golang.org/grpc/health/grpc_health_v1"
)

func main() {
	path := flag.String("config", "config.yaml", "cached-api配置文件")
	flag.Parse()
	conf, err := config.Load(*path)
	if err != nil {
		panic(err)
	}
	logger := logrus.New()
	logger.SetOutput(os.Stdout)
	logger.SetFormatter(&logrus.TextFormatter{
		DisableColors:   true,
		FullTimestamp:   true,
		TimestampFormat: "2006-01-02T15:04:05.000Z07:00",
		FieldMap: logrus.FieldMap{
			logrus.FieldKeyTime: "时间", logrus.FieldKeyLevel: "级别",
			logrus.FieldKeyMsg: "消息", logrus.FieldKeyFunc: "函数", logrus.FieldKeyFile: "文件",
		},
	})
	logger.SetReportCaller(true)
	if level, parseErr := logrus.ParseLevel(conf.Log.Level); parseErr == nil {
		logger.SetLevel(level)
	}
	if conf.SemanticSearch.Backend != "kvstore" {
		logger.Fatalf("当前版本只支持kvstore后端: %s", conf.SemanticSearch.Backend)
	}
	backend, err := cache.NewKVStore(conf)
	if err != nil {
		logger.Fatal(err)
	}

	registry := prometheus.NewRegistry()
	registry.MustRegister(collectors.NewGoCollector(), collectors.NewProcessCollector(collectors.ProcessCollectorOpts{}))
	m := metrics.New(registry)
	mux := http.NewServeMux()
	mux.Handle("/metrics", promhttp.HandlerFor(registry, promhttp.HandlerOpts{}))
	mux.HandleFunc("/health", func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"status":"ok"}`))
	})
	go func() {
		if err := http.ListenAndServe(fmt.Sprintf("%s:%d", conf.Server.IP, conf.Server.HealthPort), mux); err != nil {
			logger.Fatal(err)
		}
	}()

	listener, err := net.Listen("tcp", fmt.Sprintf("%s:%d", conf.Server.IP, conf.Server.Port))
	if err != nil {
		logger.Fatal(err)
	}
	server := grpc.NewServer(grpc.StreamInterceptor(auth.Stream(conf.Server.AccessToken)))
	proto.RegisterAnswerServer(server, service.New(conf, backend, cache.NewEmbedder(conf), tokenizer.New(conf), logger, m))
	healthServer := health.NewServer()
	grpc_health_v1.RegisterHealthServer(server, healthServer)
	healthServer.SetServingStatus("", grpc_health_v1.HealthCheckResponse_SERVING)
	logger.WithFields(logrus.Fields{"RPC端口": conf.Server.Port, "健康检查端口": conf.Server.HealthPort, "存储后端": conf.SemanticSearch.Backend}).Info("cached-api启动完成")
	if err := server.Serve(listener); err != nil {
		logger.Fatal(err)
	}
}
