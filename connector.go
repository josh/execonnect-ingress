package main

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"path/filepath"
	"reflect"
	"runtime/debug"
	"strings"
	"sync/atomic"

	"github.com/boldsoftware/exe.dev/execonnect"
	connectapi "github.com/boldsoftware/exe.dev/execonnect/pkg/api/exe/connect/v1"
)

const execonnectModule = "github.com/boldsoftware/exe.dev/execonnect"

// connector runs the tunnel to exe.dev for one enrolled External Connection.
type connector struct {
	state     execonnect.State
	logger    *slog.Logger
	updates   chan execonnect.EndpointUpdate
	endpoints atomic.Pointer[map[string]route]
	ready     atomic.Bool
}

func newConnector(stateDir string, logger *slog.Logger) (*connector, error) {
	state, err := execonnect.LoadState(filepath.Join(stateDir, "state.json"))
	if err != nil {
		return nil, fmt.Errorf("load enrollment: %w", err)
	}
	if !state.Enrolled {
		return nil, fmt.Errorf("%s holds no enrollment", stateDir)
	}
	return &connector{
		state:   state,
		logger:  logger,
		updates: make(chan execonnect.EndpointUpdate, 1),
	}, nil
}

// Start keeps the tunnel up until ctx ends or exe.dev rejects the connection.
func (c *connector) Start(ctx context.Context) error {
	setConnectorVersion()

	publicKey, err := c.state.WireGuardPrivateKey.Public().MarshalText()
	if err != nil {
		return fmt.Errorf("encode WireGuard public key: %w", err)
	}
	tunnel, err := execonnect.NewWireGuardTunnel(c.state.WireGuardPrivateKey)
	if err != nil {
		return err
	}
	defer tunnel.Close()

	proxy := newProxy(c.endpoint, c.logger)
	server := proxy.server()
	defer server.Close()
	serveErr := make(chan error, 1)
	go func() { serveErr <- server.Serve(proxy) }()

	flows, err := execonnect.NewFlowServer(ctx, c.state.ExternalConnectionID, proxy.dial, func(err error) {
		c.logger.Error("flow failed", "error", err)
	})
	if err != nil {
		return err
	}
	defer flows.Close()

	client, err := execonnect.DialExed(c.state.ExedURL)
	if err != nil {
		return err
	}
	defer client.Close()

	control := make(chan error, 1)
	controlCtx, cancel := context.WithCancel(ctx)
	defer cancel()
	go func() {
		control <- execonnect.RunControlStream(controlCtx, client, c.state.Credentials(), string(publicKey), c.updates,
			func(ctx context.Context, message *connectapi.ControlMessage) error {
				if err := tunnel.HandleControlMessage(ctx, message); err != nil {
					return err
				}
				if err := flows.SetNetwork(tunnel.Net(), tunnel.Address()); err != nil {
					return err
				}
				c.logger.Info("tunnel configured")
				c.ready.Store(true)
				return nil
			}, c.controlEvent)
	}()

	select {
	case err = <-control:
		connectedGauge.Set(0)
		if err != nil {
			return fmt.Errorf("control connection stopped: %w", err)
		}
		return nil
	case err = <-serveErr:
		cancel()
		<-control
		connectedGauge.Set(0)
		return fmt.Errorf("proxy stopped: %w", err)
	}
}

func (c *connector) controlEvent(event execonnect.ControlEvent) error {
	switch event.Kind {
	case execonnect.ControlConnected:
		connectedGauge.Set(1)
		c.logger.Info("control connected")
	case execonnect.ControlDisconnected:
		connectedGauge.Set(0)
		c.logger.Warn("control disconnected", "error", event.Err)
	case execonnect.ControlRetrying:
		c.logger.Info("control retrying", "attempt", event.Attempt, "delay", event.Delay.String())
	}
	return nil
}

// publish replaces the endpoint list. Only the reconciler calls it, one call at a time.
func (c *connector) publish(endpoints map[string]route) error {
	if current := c.endpoints.Load(); current != nil && reflect.DeepEqual(*current, endpoints) {
		return nil
	}
	list := make([]execonnect.Endpoint, 0, len(endpoints))
	for _, e := range endpoints {
		list = append(list, e.Endpoint)
	}
	// An invalid list would end the control stream, so reject it here.
	if _, err := execonnect.BuildEndpointSnapshot(list); err != nil {
		return err
	}
	c.endpoints.Store(&endpoints)
	select {
	case <-c.updates:
	default:
	}
	c.updates <- execonnect.EndpointUpdate{Endpoints: list}
	return nil
}

func (c *connector) endpoint(name string) (route, bool) {
	endpoints := c.endpoints.Load()
	if endpoints == nil {
		return route{}, false
	}
	e, ok := (*endpoints)[name]
	return e, ok
}

func (c *connector) readyz(*http.Request) error {
	if !c.ready.Load() {
		return errors.New("tunnel is not configured yet")
	}
	return nil
}

// setConnectorVersion reports the embedded library's version to exe.dev, which
// otherwise sees "unknown".
func setConnectorVersion() {
	info, ok := debug.ReadBuildInfo()
	if !ok {
		return
	}
	for _, dep := range info.Deps {
		if dep.Path == execonnectModule {
			execonnect.Version = strings.TrimPrefix(dep.Version, "v")
		}
	}
}
