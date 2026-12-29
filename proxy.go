package main

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net"
	"net/http"
	"net/http/httputil"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/boldsoftware/exe.dev/execonnect"
)

// sourceVMHeader is the header exe.dev itself sets on VM-to-VM integrations.
const sourceVMHeader = "X-Exedev-Source-Vm"

// statusClientClosed is what nginx logs when the client gives up first.
const statusClientClosed = 499

// proxy serves tunnel connections as HTTP and names the calling VM to backends.
// It is the net.Listener of its own HTTP server.
type proxy struct {
	lookup    func(name string) (route, bool)
	logger    *slog.Logger
	transport *http.Transport
	conns     chan net.Conn
	closed    chan struct{}
	closeOnce sync.Once
}

// flowConn carries what exe.dev said about one tunnel connection.
type flowConn struct {
	net.Conn
	endpoint string
	vm       string
}

type flowKey struct{}

func newProxy(lookup func(string) (route, bool), logger *slog.Logger) *proxy {
	return &proxy{
		lookup: lookup,
		logger: logger,
		transport: &http.Transport{
			DialContext:        (&net.Dialer{Timeout: 30 * time.Second}).DialContext,
			DisableCompression: true,
			// A reused connection can be closed by the backend just as a request
			// goes out, and a POST can't be retried.
			DisableKeepAlives: true,
		},
		conns:  make(chan net.Conn),
		closed: make(chan struct{}),
	}
}

func (p *proxy) server() *http.Server {
	return &http.Server{
		Handler: p,
		ConnContext: func(ctx context.Context, conn net.Conn) context.Context {
			return context.WithValue(ctx, flowKey{}, conn)
		},
		ErrorLog: slog.NewLogLogger(p.logger.Handler(), slog.LevelError),
	}
}

// dial is the execonnect.EndpointDialer. It hands the server one end of a pipe.
func (p *proxy) dial(ctx context.Context, flow execonnect.FlowContext, endpoint string, _ int) (net.Conn, error) {
	if _, ok := p.lookup(endpoint); !ok {
		return nil, fmt.Errorf("unknown endpoint %q", endpoint)
	}
	tunnel, server := net.Pipe()
	select {
	case p.conns <- &flowConn{Conn: server, endpoint: endpoint, vm: flow.VMName}:
		return tunnel, nil
	case <-p.closed:
		return nil, net.ErrClosed
	case <-ctx.Done():
		return nil, ctx.Err()
	}
}

func (p *proxy) Accept() (net.Conn, error) {
	select {
	case conn := <-p.conns:
		return conn, nil
	case <-p.closed:
		return nil, net.ErrClosed
	}
}

func (p *proxy) Close() error {
	p.closeOnce.Do(func() { close(p.closed) })
	return nil
}

func (p *proxy) Addr() net.Addr { return pipeAddr{} }

type pipeAddr struct{}

func (pipeAddr) Network() string { return "pipe" }
func (pipeAddr) String() string  { return "execonnect" }

func (p *proxy) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	flow := r.Context().Value(flowKey{}).(*flowConn)
	start := time.Now()
	status := http.StatusBadGateway
	defer func() {
		requestsTotal.WithLabelValues(flow.endpoint, flow.vm, strconv.Itoa(status)).Inc()
		p.logger.Info("request", "endpoint", flow.endpoint, "vm", flow.vm, "method", r.Method, "path", r.URL.Path, "status", status, "duration", time.Since(start).String())
	}()

	// The Ingress may have gone away since this connection was opened.
	endpoint, ok := p.lookup(flow.endpoint)
	if !ok {
		http.Error(w, http.StatusText(status), status)
		return
	}
	if !endpoint.allows(r.URL.Path) {
		status = http.StatusNotFound
		http.Error(w, http.StatusText(status), status)
		return
	}

	(&httputil.ReverseProxy{
		Transport: p.transport,
		Rewrite: func(r *httputil.ProxyRequest) {
			r.Out.URL.Scheme = "http"
			r.Out.URL.Host = endpoint.Target
			r.Out.URL.RawQuery = r.In.URL.RawQuery
			r.Out.Host = r.In.Host
			// ReverseProxy drops these; pass on what exe.dev sent.
			for _, name := range []string{"Forwarded", "X-Forwarded-For", "X-Forwarded-Host", "X-Forwarded-Proto"} {
				if values, ok := r.In.Header[name]; ok {
					r.Out.Header[name] = values
				}
			}
			// After a switch to a protocol such as h2c, further requests would
			// reach the backend without passing through here.
			if !strings.EqualFold(r.Out.Header.Get("Upgrade"), "websocket") {
				r.Out.Header.Del("Connection")
				r.Out.Header.Del("Upgrade")
			}
			setSourceVM(r.Out.Header, flow.vm)
		},
		ModifyResponse: func(res *http.Response) error {
			status = res.StatusCode
			return nil
		},
		ErrorHandler: func(w http.ResponseWriter, r *http.Request, err error) {
			if errors.Is(err, context.Canceled) {
				status = statusClientClosed
				return
			}
			status = http.StatusBadGateway
			p.logger.Error("proxy failed", "endpoint", flow.endpoint, "vm", flow.vm, "error", err)
			w.WriteHeader(status)
		},
	}).ServeHTTP(w, r)
}

// setSourceVM replaces every spelling a client could use to pose as another VM.
// CGI-style backends read X_Exedev_Source_Vm as the same header.
func setSourceVM(header http.Header, vm string) {
	for name := range header {
		if strings.EqualFold(strings.ReplaceAll(name, "_", "-"), sourceVMHeader) {
			delete(header, name)
		}
	}
	header.Set(sourceVMHeader, vm)
}
