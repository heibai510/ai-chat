package metrics

import (
	"github.com/prometheus/client_golang/prometheus"
)

type Metrics struct {
	Requests *prometheus.CounterVec
	Stages   *prometheus.HistogramVec
	Errors   *prometheus.CounterVec
}

func New(reg prometheus.Registerer) *Metrics {
	m := &Metrics{
		Requests: prometheus.NewCounterVec(prometheus.CounterOpts{Name: "cached_api_requests_total", Help: "按回答来源统计请求"}, []string{"source", "domain"}),
		Stages:   prometheus.NewHistogramVec(prometheus.HistogramOpts{Name: "cached_api_stage_seconds", Help: "各处理阶段耗时", Buckets: prometheus.DefBuckets}, []string{"stage"}),
		Errors:   prometheus.NewCounterVec(prometheus.CounterOpts{Name: "cached_api_errors_total", Help: "按阶段统计错误"}, []string{"stage"}),
	}
	reg.MustRegister(m.Requests, m.Stages, m.Errors)
	return m
}
