// Package metrics owns the Prometheus registry and the service's collectors.
package metrics

import (
	"github.com/prometheus/client_golang/prometheus"
	"github.com/prometheus/client_golang/prometheus/collectors"
)

// Metrics holds the registry and the collectors shared by the whole service.
type Metrics struct {
	Registry *prometheus.Registry

	HTTPRequests *prometheus.CounterVec
	HTTPDuration *prometheus.HistogramVec

	// RenderDuration covers successful renders: compiling only, without the
	// wait for a compile slot.
	RenderDuration *prometheus.HistogramVec
	// RenderFailures counts failed renders by reason (see package render).
	RenderFailures *prometheus.CounterVec
}

// New creates a registry with the Go and process collectors and the service
// metrics registered.
func New() *Metrics {
	m := &Metrics{
		Registry: prometheus.NewRegistry(),
		HTTPRequests: prometheus.NewCounterVec(prometheus.CounterOpts{
			Name: "doc_renderer_http_requests_total",
			Help: "HTTP requests handled by the API server.",
		}, []string{"route", "method", "status"}),
		HTTPDuration: prometheus.NewHistogramVec(prometheus.HistogramOpts{
			Name:    "doc_renderer_http_request_duration_seconds",
			Help:    "HTTP request latency of the API server.",
			Buckets: prometheus.DefBuckets,
		}, []string{"route", "method"}),
		RenderDuration: prometheus.NewHistogramVec(prometheus.HistogramOpts{
			Name:    "doc_renderer_render_duration_seconds",
			Help:    "Time to compile a document, for successful renders, excluding the wait for a slot.",
			Buckets: []float64{.05, .1, .15, .2, .3, .5, .75, 1, 1.5, 2, 3, 4, 6, 10},
		}, []string{"template", "version"}),
		RenderFailures: prometheus.NewCounterVec(prometheus.CounterOpts{
			Name: "doc_renderer_render_failures_total",
			Help: "Failed renders, by reason (busy, timeout, canceled, compile_error, internal).",
		}, []string{"template", "version", "reason"}),
	}
	m.Registry.MustRegister(
		collectors.NewGoCollector(),
		collectors.NewProcessCollector(collectors.ProcessCollectorOpts{}),
		m.HTTPRequests, m.HTTPDuration, m.RenderDuration, m.RenderFailures,
	)
	return m
}
