package main

import (
	"flag"
	"fmt"
	"log/slog"
	"net/http"
	"os"
	"time"

	"github.com/go-logr/logr"
	promversion "github.com/prometheus/common/version"
	"k8s.io/apimachinery/pkg/runtime"
	clientgoscheme "k8s.io/client-go/kubernetes/scheme"
	ctrl "sigs.k8s.io/controller-runtime"
	"sigs.k8s.io/controller-runtime/pkg/healthz"
	metricsserver "sigs.k8s.io/controller-runtime/pkg/metrics/server"
)

const name = "execonnect-ingress"

const version = "0.1.0"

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
	socket := flag.String("socket", "/run/execonnect/control/control.sock", "execonnect daemon control socket")
	class := flag.String("ingress-class", "execonnect", "ingressClassName this controller serves")
	prune := flag.Bool("prune", true, "remove endpoints that no Ingress claims")
	resync := flag.Duration("resync-interval", 5*time.Minute, "how often to restore drifted endpoints")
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

	d := newDaemon(*socket)
	r := &reconciler{
		client:        mgr.GetClient(),
		daemon:        d,
		recorder:      mgr.GetEventRecorder(name),
		class:         *class,
		clusterDomain: *clusterDomain,
		prune:         *prune,
		resync:        *resync,
	}
	if err := r.setup(mgr); err != nil {
		return err
	}

	if err := mgr.AddHealthzCheck("healthz", healthz.Ping); err != nil {
		return err
	}
	if err := mgr.AddReadyzCheck("daemon", func(req *http.Request) error {
		_, err := d.status(req.Context())
		return err
	}); err != nil {
		return err
	}

	return mgr.Start(ctrl.SetupSignalHandler())
}
