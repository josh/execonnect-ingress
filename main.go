package main

import (
	"flag"
	"fmt"
	"log/slog"
	"os"

	"github.com/go-logr/logr"
	promversion "github.com/prometheus/common/version"
	"k8s.io/apimachinery/pkg/runtime"
	clientgoscheme "k8s.io/client-go/kubernetes/scheme"
	ctrl "sigs.k8s.io/controller-runtime"
	"sigs.k8s.io/controller-runtime/pkg/healthz"
	metricsserver "sigs.k8s.io/controller-runtime/pkg/metrics/server"
)

const name = "execonnect-ingress"

const version = "0.3.0"

func main() {
	if promversion.Version == "" {
		promversion.Version = version
	}
	if len(os.Args) > 1 && os.Args[1] == "version" {
		fmt.Println(promversion.Print(name))
		return
	}
	if err := run(); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}

func run() error {
	stateDir := flag.String("state-dir", "/var/lib/execonnect/state", "directory holding the execonnect enrollment")
	class := flag.String("ingress-class", "execonnect", "ingressClassName this controller serves")
	clusterDomain := flag.String("cluster-domain", "cluster.local", "cluster DNS domain used to build backend Service URLs")
	metricsAddr := flag.String("metrics-bind-address", ":8080", "address for the metrics endpoint")
	probeAddr := flag.String("health-probe-bind-address", ":8081", "address for the health probes")
	flag.Parse()

	logger := slog.New(slog.NewJSONHandler(os.Stderr, nil))
	ctrl.SetLogger(logr.FromSlogHandler(logger.Handler()))
	logger.Info("starting", "version", promversion.Info())

	scheme := runtime.NewScheme()
	if err := clientgoscheme.AddToScheme(scheme); err != nil {
		return err
	}

	mgr, err := ctrl.NewManager(ctrl.GetConfigOrDie(), ctrl.Options{
		Scheme:                 scheme,
		Metrics:                metricsserver.Options{BindAddress: *metricsAddr},
		HealthProbeBindAddress: *probeAddr,
	})
	if err != nil {
		return err
	}

	c, err := newConnector(*stateDir, logger)
	if err != nil {
		return err
	}
	if err := mgr.Add(c); err != nil {
		return err
	}
	r := &reconciler{
		client:        mgr.GetClient(),
		connector:     c,
		recorder:      mgr.GetEventRecorder(name),
		class:         *class,
		clusterDomain: *clusterDomain,
	}
	if err := r.setup(mgr); err != nil {
		return err
	}

	if err := mgr.AddHealthzCheck("healthz", healthz.Ping); err != nil {
		return err
	}
	if err := mgr.AddReadyzCheck("tunnel", c.readyz); err != nil {
		return err
	}

	return mgr.Start(ctrl.SetupSignalHandler())
}
