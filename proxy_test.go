package main

import (
	"bufio"
	"context"
	"crypto/sha256"
	"fmt"
	"io"
	"log/slog"
	"net"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/boldsoftware/exe.dev/execonnect"
	"github.com/boldsoftware/exe.dev/execonnect/vpctunnel"
)

const testConnectionID = "ec-test"

// startTunnel runs the proxy behind the library's own flow handling and
// returns the address exe.dev would connect to through the tunnel.
func startTunnel(t *testing.T, backend http.Handler, paths ...pathRule) string {
	t.Helper()
	upstream := httptest.NewServer(backend)
	t.Cleanup(upstream.Close)

	endpoint, err := execonnect.NormalizeEndpoint("app", upstream.URL, "")
	if err != nil {
		t.Fatal(err)
	}
	p := newProxy(func(name string) (route, bool) {
		return route{Endpoint: endpoint, paths: paths}, name == "app"
	}, slog.New(slog.DiscardHandler))
	server := p.server()
	t.Cleanup(func() { server.Close() })
	go server.Serve(p)

	tunnel, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { tunnel.Close() })
	go func() {
		for {
			conn, err := tunnel.Accept()
			if err != nil {
				return
			}
			go execonnect.HandleFlow(t.Context(), conn, testConnectionID, p.dial)
		}
	}()
	return tunnel.Addr().String()
}

// connectVM opens a tunnel connection on behalf of vm.
func connectVM(tunnel, endpoint, vm string) (net.Conn, error) {
	header, err := vpctunnel.FormatFlowProxyV2Header(testConnectionID, endpoint, 80, vpctunnel.FlowContext{IntegrationName: "app", VMName: vm})
	if err != nil {
		return nil, err
	}
	conn, err := net.Dial("tcp", tunnel)
	if err != nil {
		return nil, err
	}
	if _, err := conn.Write(header); err != nil {
		conn.Close()
		return nil, err
	}
	return conn, nil
}

func dialVM(t *testing.T, tunnel, endpoint, vm string) net.Conn {
	t.Helper()
	conn, err := connectVM(tunnel, endpoint, vm)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { conn.Close() })
	return conn
}

func vmClient(t *testing.T, tunnel, vm string) *http.Client {
	transport := &http.Transport{
		// More at once would overflow the listen queue on macOS.
		MaxConnsPerHost: 20,
		DialContext: func(context.Context, string, string) (net.Conn, error) {
			return connectVM(tunnel, "app", vm)
		},
	}
	t.Cleanup(transport.CloseIdleConnections)
	return &http.Client{Transport: transport}
}

func TestEachRequestCarriesItsOwnVM(t *testing.T) {
	t.Parallel()
	tunnel := startTunnel(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		fmt.Fprint(w, strings.Join(r.Header.Values(sourceVMHeader), ","))
	}))
	var wait sync.WaitGroup
	for _, vm := range []string{"vm-a", "vm-b"} {
		client := vmClient(t, tunnel, vm)
		for range 100 {
			wait.Go(func() {
				res, err := client.Get("http://app.test/")
				if err != nil {
					t.Error(err)
					return
				}
				defer res.Body.Close()
				if body, _ := io.ReadAll(res.Body); string(body) != vm {
					t.Errorf("backend saw %q, want %q", body, vm)
				}
			})
		}
	}
	wait.Wait()
}

func TestForgedVMIsReplaced(t *testing.T) {
	t.Parallel()
	seen := make(chan http.Header, 1)
	tunnel := startTunnel(t, http.HandlerFunc(func(_ http.ResponseWriter, r *http.Request) {
		seen <- r.Header
	}))
	for name, forged := range map[string]string{
		"once":            "X-Exedev-Source-Vm: evil\r\n",
		"twice":           "X-Exedev-Source-Vm: evil\r\nx-exedev-source-vm: evil\r\n",
		"underscores":     "X_Exedev_Source_Vm: evil\r\nx-exedev_source-vm: evil\r\n",
		"named as hop":    "Connection: X-Exedev-Source-Vm\r\nX-Exedev-Source-Vm: evil\r\n",
		"without forging": "",
	} {
		t.Run(name, func(t *testing.T) {
			conn := dialVM(t, tunnel, "app", "vm-a")
			fmt.Fprintf(conn, "GET / HTTP/1.1\r\nHost: app.test\r\n%s\r\n", forged)
			res, err := http.ReadResponse(bufio.NewReader(conn), nil)
			if err != nil {
				t.Fatal(err)
			}
			res.Body.Close()
			for name, values := range <-seen {
				if strings.Contains(strings.Join(values, ","), "evil") {
					t.Errorf("backend saw forged %s: %q", name, values)
				}
				if name == sourceVMHeader && (len(values) != 1 || values[0] != "vm-a") {
					t.Errorf("%s = %q, want vm-a once", name, values)
				}
			}
		})
	}
}

func TestRequestIsPassedThroughUnchanged(t *testing.T) {
	t.Parallel()
	seen := make(chan *http.Request, 1)
	tunnel := startTunnel(t, http.HandlerFunc(func(_ http.ResponseWriter, r *http.Request) {
		seen <- r
	}))
	req, err := http.NewRequest(http.MethodGet, "http://app.int.test/a%2Fb//c?x=1;y=2", nil)
	if err != nil {
		t.Fatal(err)
	}
	req.Header.Set("Authorization", "Bearer token")
	req.Header.Set("X-Forwarded-Proto", "https")
	req.Header.Set("X-Forwarded-For", "192.0.2.1")
	req.Header.Set("Accept-Encoding", "br")
	res, err := vmClient(t, tunnel, "vm-a").Do(req)
	if err != nil {
		t.Fatal(err)
	}
	res.Body.Close()
	got := <-seen
	if got.Host != "app.int.test" {
		t.Errorf("Host = %q", got.Host)
	}
	if got.RequestURI != "/a%2Fb//c?x=1;y=2" {
		t.Errorf("RequestURI = %q", got.RequestURI)
	}
	for _, name := range []string{"Authorization", "X-Forwarded-Proto", "X-Forwarded-For", "Accept-Encoding"} {
		if got.Header.Get(name) != req.Header.Get(name) {
			t.Errorf("%s = %q, want %q", name, got.Header.Get(name), req.Header.Get(name))
		}
	}
}

func TestStreamsBeforeTheResponseEnds(t *testing.T) {
	t.Parallel()
	release := make(chan struct{})
	tunnel := startTunnel(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		fmt.Fprintln(w, "first")
		w.(http.Flusher).Flush()
		<-release
		fmt.Fprintln(w, "last")
	}))
	res, err := vmClient(t, tunnel, "vm-a").Get("http://app.test/")
	if err != nil {
		t.Fatal(err)
	}
	defer res.Body.Close()
	lines := bufio.NewReader(res.Body)
	if line, err := lines.ReadString('\n'); line != "first\n" {
		t.Fatalf("first line = %q, %v", line, err)
	}
	close(release)
	if line, err := lines.ReadString('\n'); line != "last\n" {
		t.Fatalf("last line = %q, %v", line, err)
	}
}

func TestQuietRequestIsNotCutOff(t *testing.T) {
	t.Parallel()
	tunnel := startTunnel(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		time.Sleep(3 * time.Second)
		fmt.Fprint(w, "done")
	}))
	res, err := vmClient(t, tunnel, "vm-a").Get("http://app.test/")
	if err != nil {
		t.Fatal(err)
	}
	defer res.Body.Close()
	if body, _ := io.ReadAll(res.Body); string(body) != "done" {
		t.Fatalf("body = %q", body)
	}
}

func TestLargeUpload(t *testing.T) {
	t.Parallel()
	tunnel := startTunnel(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		hash := sha256.New()
		n, _ := io.Copy(hash, r.Body)
		fmt.Fprintf(w, "%d %x", n, hash.Sum(nil))
	}))
	upload := strings.Repeat("0123456789abcdef", 4<<20)
	res, err := vmClient(t, tunnel, "vm-a").Post("http://app.test/", "application/octet-stream", strings.NewReader(upload))
	if err != nil {
		t.Fatal(err)
	}
	defer res.Body.Close()
	want := fmt.Sprintf("%d %x", len(upload), sha256.Sum256([]byte(upload)))
	if body, _ := io.ReadAll(res.Body); string(body) != want {
		t.Fatalf("backend received %q, want %q", body, want)
	}
}

func TestWebSocketUpgrade(t *testing.T) {
	t.Parallel()
	tunnel := startTunnel(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Upgrade") != "websocket" {
			t.Errorf("Upgrade = %q", r.Header.Get("Upgrade"))
		}
		conn, rw, err := http.NewResponseController(w).Hijack()
		if err != nil {
			t.Error(err)
			return
		}
		defer conn.Close()
		fmt.Fprintf(rw, "HTTP/1.1 101 Switching Protocols\r\nConnection: Upgrade\r\nUpgrade: websocket\r\n\r\n%s\n", r.Header.Get(sourceVMHeader))
		rw.Flush()
		line, _ := rw.ReadString('\n')
		fmt.Fprint(rw, "echo "+line)
		rw.Flush()
	}))
	conn := dialVM(t, tunnel, "app", "vm-a")
	fmt.Fprint(conn, "GET / HTTP/1.1\r\nHost: app.test\r\nConnection: Upgrade\r\nUpgrade: websocket\r\n\r\n")
	reader := bufio.NewReader(conn)
	res, err := http.ReadResponse(reader, nil)
	if err != nil {
		t.Fatal(err)
	}
	if res.StatusCode != http.StatusSwitchingProtocols {
		t.Fatalf("status = %s", res.Status)
	}
	if line, _ := reader.ReadString('\n'); line != "vm-a\n" {
		t.Fatalf("VM = %q", line)
	}
	fmt.Fprintln(conn, "hello")
	if line, _ := reader.ReadString('\n'); line != "echo hello\n" {
		t.Fatalf("echo = %q", line)
	}
	if _, err := reader.ReadByte(); err != io.EOF {
		t.Fatalf("after the backend closed: %v, want EOF", err)
	}
}

func TestOnlyAllowedPathsReachTheBackend(t *testing.T) {
	t.Parallel()
	seen := make(chan string, 1)
	tunnel := startTunnel(t, http.HandlerFunc(func(_ http.ResponseWriter, r *http.Request) {
		seen <- r.RequestURI
	}), pathRule{path: "/v1/models", exact: true}, pathRule{path: "/files"})
	for request, allowed := range map[string]bool{
		"GET /v1/models":                true,
		"GET /v1/models?x=/../admin":    true,
		"GET /files/a%2Fb":              true,
		"GET http://app.test/v1/models": true,
		"GET /":                         false,
		"GET /admin?/v1/models":         false,
		"GET /v1/models/../../admin":    false,
		"GET /files/../admin":           false,
		"GET /files/%2e%2e/admin":       false,
		"GET /files/..%2fadmin":         false,
		"GET //app.test/v1/models":      false,
		"GET http://app.test/admin":     false,
		"CONNECT app.test:80":           false,
		"POST /admin":                   false,
		"GET /v1/models%00":             false,
		"GET /files/..;/admin":          false,
		"GET /files/..%5cadmin":         false,
		"GET /filesystem":               false,
		"GET /V1/models":                false,
		"GET /v1/models/":               false,
	} {
		t.Run(request, func(t *testing.T) {
			conn := dialVM(t, tunnel, "app", "vm-a")
			fmt.Fprintf(conn, "%s HTTP/1.1\r\nHost: app.test\r\n\r\n", request)
			res, err := http.ReadResponse(bufio.NewReader(conn), nil)
			if err != nil {
				t.Fatal(err)
			}
			res.Body.Close()
			want := http.StatusNotFound
			if allowed {
				want = http.StatusOK
			}
			if res.StatusCode != want {
				t.Errorf("status = %s, want %d", res.Status, want)
			}
			select {
			case uri := <-seen:
				if !allowed {
					t.Errorf("backend received %q", uri)
				}
			default:
				if allowed {
					t.Error("backend received nothing")
				}
			}
		})
	}
}

func TestOnlyWebSocketUpgradesPass(t *testing.T) {
	t.Parallel()
	seen := make(chan http.Header, 1)
	tunnel := startTunnel(t, http.HandlerFunc(func(_ http.ResponseWriter, r *http.Request) {
		seen <- r.Header
	}))
	for _, upgrade := range []string{"h2c", "websocket, h2c", "TLS/1.3"} {
		conn := dialVM(t, tunnel, "app", "vm-a")
		fmt.Fprintf(conn, "GET / HTTP/1.1\r\nHost: app.test\r\nConnection: Upgrade, HTTP2-Settings\r\nHTTP2-Settings: AAMAAABk\r\nUpgrade: %s\r\n\r\n", upgrade)
		res, err := http.ReadResponse(bufio.NewReader(conn), nil)
		if err != nil {
			t.Fatal(err)
		}
		res.Body.Close()
		for name, values := range <-seen {
			if name == "Upgrade" || name == "Connection" && !strings.EqualFold(values[0], "close") {
				t.Errorf("Upgrade: %s reached the backend as %s: %q", upgrade, name, values)
			}
		}
	}
}

func TestUnknownEndpointIsRefused(t *testing.T) {
	t.Parallel()
	tunnel := startTunnel(t, http.NotFoundHandler())
	conn := dialVM(t, tunnel, "other", "vm-a")
	fmt.Fprint(conn, "GET / HTTP/1.1\r\nHost: app.test\r\n\r\n")
	if res, err := http.ReadResponse(bufio.NewReader(conn), nil); err == nil {
		t.Fatalf("got %s, want a closed connection", res.Status)
	}
}
