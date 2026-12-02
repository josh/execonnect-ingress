package main

import (
	"github.com/prometheus/client_golang/prometheus"
	versioncollector "github.com/prometheus/client_golang/prometheus/collectors/version"
	"sigs.k8s.io/controller-runtime/pkg/metrics"
)

var (
	connectedGauge = prometheus.NewGauge(prometheus.GaugeOpts{
		Name: "execonnect_connected",
		Help: "Whether the execonnect daemon's control connection to exe.dev is up.",
	})
	endpointsGauge = prometheus.NewGauge(prometheus.GaugeOpts{
		Name: "execonnect_endpoints",
		Help: "Endpoints the execonnect daemon publishes.",
	})
	publishedGauge = prometheus.NewGaugeVec(prometheus.GaugeOpts{
		Name: "execonnect_ingress_published",
		Help: "Whether the Ingress's endpoint is published.",
	}, []string{"namespace", "ingress"})
)

func init() {
	metrics.Registry.MustRegister(connectedGauge, endpointsGauge, publishedGauge, versioncollector.NewCollector("execonnect_ingress"))
}

func boolValue(b bool) float64 {
	if b {
		return 1
	}
	return 0
}
