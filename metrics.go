package main

import (
	"github.com/prometheus/client_golang/prometheus"
	versioncollector "github.com/prometheus/client_golang/prometheus/collectors/version"
	"sigs.k8s.io/controller-runtime/pkg/metrics"
)

var (
	connectedGauge = prometheus.NewGauge(prometheus.GaugeOpts{
		Name: "execonnect_connected",
		Help: "Whether the control connection to exe.dev is up.",
	})
	endpointsGauge = prometheus.NewGauge(prometheus.GaugeOpts{
		Name: "execonnect_endpoints",
		Help: "Endpoints published to exe.dev.",
	})
	publishedGauge = prometheus.NewGaugeVec(prometheus.GaugeOpts{
		Name: "execonnect_ingress_published",
		Help: "Whether the Ingress's endpoint is published.",
	}, []string{"namespace", "ingress"})
	requestsTotal = prometheus.NewCounterVec(prometheus.CounterOpts{
		Name: "execonnect_requests_total",
		Help: "Requests from exe.dev VMs, by endpoint, VM and status code.",
	}, []string{"endpoint", "vm", "code"})
)

func init() {
	metrics.Registry.MustRegister(connectedGauge, endpointsGauge, publishedGauge, requestsTotal, versioncollector.NewCollector("execonnect_ingress"))
}

func boolValue(b bool) float64 {
	if b {
		return 1
	}
	return 0
}
