package main

import (
	"testing"

	networkingv1 "k8s.io/api/networking/v1"
)

func TestPrefixPaths(t *testing.T) {
	for _, test := range []struct {
		rule, path string
		want       bool
	}{
		{"/", "/", true},
		{"/", "/a/b", true},
		{"/", "/a/../b", false},
		{"/v1", "/v1", true},
		{"/v1", "/v1/", true},
		{"/v1", "/v1/models", true},
		{"/v1", "/v1..2", false},
		{"/v1", "/v1/a..b", true},
		{"/v1", "/v11", false},
		{"/v1/", "/v1", true},
		{"/v1/", "/v1/models", true},
	} {
		if got := (route{paths: []pathRule{{path: test.rule}}}).allows(test.path); got != test.want {
			t.Errorf("rule %s allows %s = %v, want %v", test.rule, test.path, got, test.want)
		}
	}
}

func TestIngressesThatCannotBeLimitedAreRejected(t *testing.T) {
	backend := func(name string) networkingv1.IngressBackend {
		return networkingv1.IngressBackend{Service: &networkingv1.IngressServiceBackend{Name: name, Port: networkingv1.ServiceBackendPort{Number: 80}}}
	}
	path := func(value string, kind networkingv1.PathType, name string) networkingv1.HTTPIngressPath {
		return networkingv1.HTTPIngressPath{Path: value, PathType: &kind, Backend: backend(name)}
	}
	rule := func(paths ...networkingv1.HTTPIngressPath) networkingv1.IngressRule {
		return networkingv1.IngressRule{HTTP: &networkingv1.HTTPIngressRuleValue{Paths: paths}}
	}
	const exact, prefix = networkingv1.PathTypeExact, networkingv1.PathTypePrefix
	app := backend("app")
	withHost := rule(path("/v1", prefix, "app"))
	withHost.Host = "app.test"
	namedPort := path("/v1", prefix, "app")
	namedPort.Backend.Service.Port = networkingv1.ServiceBackendPort{Name: "http"}

	for name, test := range map[string]struct {
		backend *networkingv1.IngressBackend
		rules   []networkingv1.IngressRule
		valid   bool
	}{
		"default backend": {backend: &app, valid: true},
		"paths":           {rules: []networkingv1.IngressRule{rule(path("/v1", prefix, "app"), path("/up", exact, "app"))}, valid: true},
		"nothing":         {},
		"both":            {backend: &app, rules: []networkingv1.IngressRule{rule(path("/v1", prefix, "app"))}},
		"empty rule":      {rules: []networkingv1.IngressRule{{}}},
		"no paths":        {rules: []networkingv1.IngressRule{rule()}},
		"host":            {rules: []networkingv1.IngressRule{withHost}},
		"two rules":       {rules: []networkingv1.IngressRule{rule(path("/v1", prefix, "app")), rule(path("/v2", prefix, "app"))}},
		"two backends":    {rules: []networkingv1.IngressRule{rule(path("/v1", prefix, "app"), path("/v2", prefix, "other"))}},
		"named port":      {rules: []networkingv1.IngressRule{rule(namedPort)}},
		"path type":       {rules: []networkingv1.IngressRule{rule(path("/v1", networkingv1.PathTypeImplementationSpecific, "app"))}},
	} {
		t.Run(name, func(t *testing.T) {
			got, err := routeFor(&networkingv1.Ingress{Namespace: "app", Spec: networkingv1.IngressSpec{
				TLS:            []networkingv1.IngressTLS{{Hosts: []string{"app"}}},
				DefaultBackend: test.backend,
				Rules:          test.rules,
			}}, "cluster.local")
			if (err == nil) != test.valid {
				t.Fatalf("error = %v, want valid = %v", err, test.valid)
			}
			if test.valid && (got.paths == nil) != (len(test.rules) == 0) {
				t.Fatalf("paths = %v", got.paths)
			}
		})
	}
}
