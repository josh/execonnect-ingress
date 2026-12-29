package main

import (
	"errors"
	"fmt"
	"slices"
	"strings"

	"github.com/boldsoftware/exe.dev/execonnect"
	networkingv1 "k8s.io/api/networking/v1"
	"k8s.io/apimachinery/pkg/api/equality"
)

// route is an endpoint and the paths VMs may request on it.
type route struct {
	execonnect.Endpoint
	paths []pathRule // nil allows every path
}

type pathRule struct {
	path  string
	exact bool
}

func (r route) allows(path string) bool {
	if r.paths == nil {
		return true
	}
	// A backend that resolves ".." could end up outside the allowed path.
	if hasParentSegment(path) {
		return false
	}
	return slices.ContainsFunc(r.paths, func(rule pathRule) bool {
		if rule.exact {
			return path == rule.path
		}
		prefix := strings.TrimSuffix(rule.path, "/")
		return path == prefix || strings.HasPrefix(path, prefix+"/")
	})
}

// hasParentSegment also finds the spellings some servers accept: "..\" and "..;x/".
func hasParentSegment(path string) bool {
	for segment := range strings.FieldsFuncSeq(path, func(c rune) bool { return c == '/' || c == '\\' }) {
		if name, _, _ := strings.Cut(segment, ";"); name == ".." {
			return true
		}
	}
	return false
}

// backendFor returns the one Service behind an Ingress and the paths its rules allow.
func backendFor(ing *networkingv1.Ingress) (*networkingv1.IngressBackend, []pathRule, error) {
	if len(ing.Spec.Rules) == 0 {
		return ing.Spec.DefaultBackend, nil, nil
	}
	if ing.Spec.DefaultBackend != nil {
		return nil, nil, errors.New("set spec.rules or spec.defaultBackend, not both; a default backend would serve every path")
	}
	if len(ing.Spec.Rules) != 1 || ing.Spec.Rules[0].Host != "" {
		return nil, nil, errors.New("spec.rules must be a single rule without a host")
	}
	http := ing.Spec.Rules[0].HTTP
	if http == nil || len(http.Paths) == 0 {
		return nil, nil, errors.New("spec.rules must list at least one path")
	}
	var paths []pathRule
	for _, p := range http.Paths {
		if p.PathType == nil || *p.PathType != networkingv1.PathTypeExact && *p.PathType != networkingv1.PathTypePrefix {
			return nil, nil, fmt.Errorf("path %q must have pathType Exact or Prefix", p.Path)
		}
		if !equality.Semantic.DeepEqual(p.Backend, http.Paths[0].Backend) {
			return nil, nil, errors.New("every path must have the same backend")
		}
		paths = append(paths, pathRule{path: p.Path, exact: *p.PathType == networkingv1.PathTypeExact})
	}
	return &http.Paths[0].Backend, paths, nil
}
