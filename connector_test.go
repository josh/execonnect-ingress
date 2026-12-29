package main

import (
	"testing"

	"github.com/boldsoftware/exe.dev/execonnect"
)

func TestPublishKeepsOnlyTheLatestList(t *testing.T) {
	c := &connector{updates: make(chan execonnect.EndpointUpdate, 1)}
	endpoint := func(name string) route {
		e, err := execonnect.NormalizeEndpoint(name, "http://"+name+".test", "")
		if err != nil {
			t.Fatal(err)
		}
		return route{Endpoint: e}
	}

	// The first list counts even when empty, so exe.dev drops leftovers.
	if err := c.publish(map[string]route{}); err != nil {
		t.Fatal(err)
	}
	if update := <-c.updates; len(update.Endpoints) != 0 {
		t.Fatalf("first update = %v", update)
	}

	for _, name := range []string{"a", "b"} {
		if err := c.publish(map[string]route{name: endpoint(name)}); err != nil {
			t.Fatal(err)
		}
	}
	if update := <-c.updates; len(update.Endpoints) != 1 || update.Endpoints[0].Key != "b" {
		t.Fatalf("update = %v, want only b", update)
	}
	if err := c.publish(map[string]route{"b": endpoint("b")}); err != nil {
		t.Fatal(err)
	}
	if len(c.updates) != 0 {
		t.Fatal("an unchanged list was sent again")
	}

	limited := endpoint("b")
	limited.paths = []pathRule{{path: "/v1"}}
	if err := c.publish(map[string]route{"b": limited}); err != nil {
		t.Fatal(err)
	}
	if e, _ := c.endpoint("b"); e.allows("/admin") {
		t.Fatal("a change to only the paths was ignored")
	}

	if err := c.publish(map[string]route{"c": {Endpoint: execonnect.Endpoint{Key: "c", URL: "ftp://c.test"}}}); err == nil {
		t.Fatal("an invalid list was accepted")
	}
	if _, ok := c.endpoint("b"); !ok {
		t.Fatal("a rejected list replaced the current one")
	}
}
