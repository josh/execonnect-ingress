package main

import (
	"context"
	"errors"
	"fmt"
	"sort"

	"github.com/boldsoftware/exe.dev/execonnect"
	corev1 "k8s.io/api/core/v1"
	networkingv1 "k8s.io/api/networking/v1"
	"k8s.io/apimachinery/pkg/api/equality"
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

var syncRequest = reconcile.Request{Name: "endpoints"}

type reconciler struct {
	client        client.Client
	connector     *connector
	recorder      events.EventRecorder
	class         string
	clusterDomain string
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

	desired := map[string]execonnect.Endpoint{}
	owner := map[string]*networkingv1.Ingress{}
	hostname := map[*networkingv1.Ingress]string{}
	for _, ing := range ingresses {
		e, err := endpointFor(ing, r.clusterDomain)
		if err != nil {
			r.recorder.Eventf(ing, nil, corev1.EventTypeWarning, "Invalid", "Publish", err.Error())
			continue
		}
		if other, taken := owner[e.Key]; taken {
			r.recorder.Eventf(ing, nil, corev1.EventTypeWarning, "Conflict", "Publish", "endpoint %q is already claimed by Ingress %s/%s", e.Key, other.Namespace, other.Name)
			continue
		}
		if len(desired) == execonnect.MaxEndpoints {
			r.recorder.Eventf(ing, nil, corev1.EventTypeWarning, "PublishFailed", "Publish", "exe.dev allows %d endpoints", execonnect.MaxEndpoints)
			continue
		}
		owner[e.Key] = ing
		desired[e.Key] = e
		hostname[ing] = e.Key
	}

	previous := map[string]execonnect.Endpoint{}
	if current := r.connector.endpoints.Load(); current != nil {
		previous = *current
	}
	if err := r.connector.publish(desired); err != nil {
		return ctrl.Result{}, err
	}
	endpointsGauge.Set(float64(len(desired)))

	logger := log.FromContext(ctx)
	for name, want := range desired {
		have, ok := previous[name]
		if have == want {
			continue
		}
		reason := "Published"
		if ok {
			reason = "Updated"
		}
		logger.Info("endpoint "+reason, "endpoint", name, "url", want.URL)
		r.recorder.Eventf(owner[name], nil, corev1.EventTypeNormal, reason, "Publish", "endpoint %q points at %s", name, want.URL)
	}
	for name := range previous {
		if _, ok := desired[name]; !ok {
			logger.Info("endpoint removed", "endpoint", name)
		}
	}

	publishedGauge.Reset()
	var errs []error
	for _, ing := range ingresses {
		publishedGauge.WithLabelValues(ing.Namespace, ing.Name).Set(boolValue(hostname[ing] != ""))
		if err := r.setStatus(ctx, ing, hostname[ing]); err != nil {
			errs = append(errs, err)
		}
	}
	return ctrl.Result{}, errors.Join(errs...)
}

func endpointFor(ing *networkingv1.Ingress, clusterDomain string) (execonnect.Endpoint, error) {
	if len(ing.Spec.Rules) > 0 {
		return execonnect.Endpoint{}, errors.New("spec.rules is not supported; set spec.defaultBackend")
	}
	if len(ing.Spec.TLS) != 1 || len(ing.Spec.TLS[0].Hosts) != 1 {
		return execonnect.Endpoint{}, errors.New("spec.tls must list exactly one host, the endpoint name")
	}
	backend := ing.Spec.DefaultBackend
	if backend == nil || backend.Service == nil || backend.Service.Port.Number == 0 {
		return execonnect.Endpoint{}, errors.New("spec.defaultBackend.service with a port number is required")
	}
	return execonnect.NormalizeEndpoint(
		ing.Spec.TLS[0].Hosts[0],
		fmt.Sprintf("http://%s.%s.svc.%s:%d", backend.Service.Name, ing.Namespace, clusterDomain, backend.Service.Port.Number),
		"",
	)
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
