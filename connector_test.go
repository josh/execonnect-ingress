package main

import (
	"testing"

	"github.com/boldsoftware/exe.dev/execonnect"
)

func TestPublishKeepsOnlyTheLatestList(t *testing.T) {
	c := &connector{updates: make(chan execonnect.EndpointUpdate, 1)}
	endpoint := func(name string) execonnect.Endpoint {
		e, err := execonnect.NormalizeEndpoint(name, "http://"+name+".test", "")
		if err != nil {
			t.Fatal(err)
		}
		return e
	}

	// The first list counts even when empty, so exe.dev drops leftovers.
	if err := c.publish(map[string]execonnect.Endpoint{}); err != nil {
		t.Fatal(err)
	}
	if update := <-c.updates; len(update.Endpoints) != 0 {
		t.Fatalf("first update = %v", update)
	}

	for _, name := range []string{"a", "b"} {
		if err := c.publish(map[string]execonnect.Endpoint{name: endpoint(name)}); err != nil {
			t.Fatal(err)
		}
	}
	if update := <-c.updates; len(update.Endpoints) != 1 || update.Endpoints[0].Key != "b" {
		t.Fatalf("update = %v, want only b", update)
	}
	if err := c.publish(map[string]execonnect.Endpoint{"b": endpoint("b")}); err != nil {
		t.Fatal(err)
	}
	if len(c.updates) != 0 {
		t.Fatal("an unchanged list was sent again")
	}

	if err := c.publish(map[string]execonnect.Endpoint{"c": {Key: "c", URL: "ftp://c.test"}}); err == nil {
		t.Fatal("an invalid list was accepted")
	}
	if _, ok := c.endpoint("b"); !ok {
		t.Fatal("a rejected list replaced the current one")
	}
}
