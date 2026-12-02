package main

import (
	"context"
	"errors"
	"fmt"
	"regexp"
	"sort"
	"time"

	corev1 "k8s.io/api/core/v1"
	networkingv1 "k8s.io/api/networking/v1"
	"k8s.io/apimachinery/pkg/api/equality"
	"k8s.io/apimachinery/pkg/types"
	"k8s.io/client-go/tools/events"
	ctrl "sigs.k8s.io/controller-runtime"
	"sigs.k8s.io/controller-runtime/pkg/builder"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/event"
	"sigs.k8s.io/controller-runtime/pkg/handler"
	"sigs.k8s.io/controller-runtime/pkg/log"
	"sigs.k8s.io/controller-runtime/pkg/predicate"
	"sigs.k8s.io/controller-runtime/pkg/reconcile"
	"sigs.k8s.io/controller-runtime/pkg/source"
)

var endpointName = regexp.MustCompile(`^[a-z0-9](?:[a-z0-9-]{0,61}[a-z0-9])?$`)

var syncRequest = reconcile.Request{NamespacedName: types.NamespacedName{Name: "endpoints"}}

type reconciler struct {
	client        client.Client
	daemon        *daemon
	recorder      events.EventRecorder
	class         string
	clusterDomain string
	prune         bool
	resync        time.Duration
}

func (r *reconciler) setup(mgr ctrl.Manager) error {
	all := handler.EnqueueRequestsFromMapFunc(func(context.Context, client.Object) []reconcile.Request {
		return []reconcile.Request{syncRequest}
	})
	start := make(chan event.GenericEvent, 1)
	start <- event.GenericEvent{Object: &networkingv1.Ingress{}}
	return ctrl.NewControllerManagedBy(mgr).
		Named("execonnect-ingress").
		Watches(&networkingv1.Ingress{}, all, builder.WithPredicates(predicate.GenerationChangedPredicate{})).
		WatchesRawSource(source.Channel(start, all)).
		Complete(r)
}

func (r *reconciler) Reconcile(ctx context.Context, _ ctrl.Request) (ctrl.Result, error) {
	status, err := r.daemon.status(ctx)
	if err != nil {
		connectedGauge.Set(0)
		return ctrl.Result{}, err
	}
	connectedGauge.Set(boolValue(status.Control == "connected"))

	var list networkingv1.IngressList
	if err := r.client.List(ctx, &list); err != nil {
		return ctrl.Result{}, err
	}
	var ingresses []*networkingv1.Ingress
	for i := range list.Items {
		if class := list.Items[i].Spec.IngressClassName; class != nil && *class == r.class {
			ingresses = append(ingresses, &list.Items[i])
		}
	}
	sort.SliceStable(ingresses, func(i, j int) bool {
		a, b := ingresses[i], ingresses[j]
		if !a.CreationTimestamp.Equal(&b.CreationTimestamp) {
			return a.CreationTimestamp.Before(&b.CreationTimestamp)
		}
		return a.Namespace+"/"+a.Name < b.Namespace+"/"+b.Name
	})

	desired := map[string]endpoint{}
	owner := map[string]*networkingv1.Ingress{}
	for _, ing := range ingresses {
		e, err := endpointFor(ing, r.clusterDomain)
		if err != nil {
			r.recorder.Eventf(ing, nil, corev1.EventTypeWarning, "Invalid", "Publish", err.Error())
			continue
		}
		if other, taken := owner[e.Name]; taken {
			r.recorder.Eventf(ing, nil, corev1.EventTypeWarning, "Conflict", "Publish", "endpoint %q is already claimed by Ingress %s/%s", e.Name, other.Namespace, other.Name)
			continue
		}
		owner[e.Name] = ing
		desired[e.Name] = e
	}

	live, err := r.daemon.list(ctx)
	if err != nil {
		return ctrl.Result{}, err
	}
	existing := make(map[string]endpoint, len(live))
	for _, e := range live {
		existing[e.Name] = e
	}

	logger := log.FromContext(ctx)
	var errs []error
	published := map[string]bool{}
	count := len(existing)
	for name, want := range desired {
		have, ok := existing[name]
		if ok && have == want {
			published[name] = true
			continue
		}
		reason := "Updated"
		if ok {
			err = r.daemon.update(ctx, want)
		} else {
			reason = "Published"
			err = r.daemon.add(ctx, want)
		}
		if err != nil {
			errs = append(errs, err)
			r.recorder.Eventf(owner[name], nil, corev1.EventTypeWarning, "PublishFailed", "Publish", err.Error())
			continue
		}
		if !ok {
			count++
		}
		published[name] = true
		logger.Info("endpoint "+reason, "endpoint", name, "url", want.URL)
		r.recorder.Eventf(owner[name], nil, corev1.EventTypeNormal, reason, "Publish", "endpoint %q points at %s", name, want.URL)
	}

	if r.prune {
		for name := range existing {
			if _, ok := desired[name]; ok {
				continue
			}
			if err := r.daemon.remove(ctx, name); err != nil {
				errs = append(errs, err)
				continue
			}
			count--
			logger.Info("endpoint removed", "endpoint", name)
		}
	}
	endpointsGauge.Set(float64(count))

	publishedGauge.Reset()
	for _, ing := range ingresses {
		hostname := ""
		if e, err := endpointFor(ing, r.clusterDomain); err == nil && owner[e.Name] == ing && published[e.Name] {
			hostname = e.Name
		}
		publishedGauge.WithLabelValues(ing.Namespace, ing.Name).Set(boolValue(hostname != ""))
		if err := r.setStatus(ctx, ing, hostname); err != nil {
			errs = append(errs, err)
		}
	}

	if err := errors.Join(errs...); err != nil {
		return ctrl.Result{}, err
	}
	return ctrl.Result{RequeueAfter: r.resync}, nil
}

func endpointFor(ing *networkingv1.Ingress, clusterDomain string) (endpoint, error) {
	if len(ing.Spec.Rules) > 0 {
		return endpoint{}, errors.New("spec.rules is not supported; set spec.defaultBackend")
	}
	if len(ing.Spec.TLS) != 1 || len(ing.Spec.TLS[0].Hosts) != 1 {
		return endpoint{}, errors.New("spec.tls must list exactly one host, the endpoint name")
	}
	name := ing.Spec.TLS[0].Hosts[0]
	if !endpointName.MatchString(name) {
		return endpoint{}, fmt.Errorf("endpoint name %q must be a lowercase DNS label", name)
	}
	backend := ing.Spec.DefaultBackend
	if backend == nil || backend.Service == nil || backend.Service.Port.Number == 0 {
		return endpoint{}, errors.New("spec.defaultBackend.service with a port number is required")
	}
	return endpoint{
		Name: name,
		URL:  fmt.Sprintf("http://%s.%s.svc.%s:%d", backend.Service.Name, ing.Namespace, clusterDomain, backend.Service.Port.Number),
	}, nil
}

func (r *reconciler) setStatus(ctx context.Context, ing *networkingv1.Ingress, hostname string) error {
	var want []networkingv1.IngressLoadBalancerIngress
	if hostname != "" {
		want = []networkingv1.IngressLoadBalancerIngress{{Hostname: hostname}}
	}
	if equality.Semantic.DeepEqual(ing.Status.LoadBalancer.Ingress, want) {
		return nil
	}
	patch := client.MergeFrom(ing.DeepCopy())
	ing.Status.LoadBalancer.Ingress = want
	return r.client.Status().Patch(ctx, ing, patch)
}
