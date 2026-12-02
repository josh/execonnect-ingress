package main

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"net"
	"net/http"
	"time"
)

type daemon struct {
	http *http.Client
}

type endpoint struct {
	Name          string `json:"name"`
	URL           string `json:"url"`
	TLSServerName string `json:"tls_server_name,omitempty"`
}

type daemonStatus struct {
	Service       string `json:"service"`
	Control       string `json:"control"`
	Tunnel        string `json:"tunnel"`
	EndpointCount int    `json:"endpoint_count"`
}

type daemonError struct {
	Code    string `json:"code"`
	Message string `json:"message"`
}

func (e *daemonError) Error() string {
	return e.Code + ": " + e.Message
}

type controlResponse struct {
	Endpoints []endpoint    `json:"endpoints"`
	Status    *daemonStatus `json:"status"`
	Error     *daemonError  `json:"error"`
}

func newDaemon(socket string) *daemon {
	return &daemon{http: &http.Client{
		Timeout: 10 * time.Second,
		Transport: &http.Transport{
			DialContext: func(ctx context.Context, _, _ string) (net.Conn, error) {
				return (&net.Dialer{}).DialContext(ctx, "unix", socket)
			},
		},
	}}
}

func (d *daemon) status(ctx context.Context) (daemonStatus, error) {
	out, err := d.do(ctx, http.MethodGet, "/status", nil)
	if err != nil {
		return daemonStatus{}, err
	}
	if out.Status == nil {
		return daemonStatus{}, fmt.Errorf("GET /status: no status in response")
	}
	return *out.Status, nil
}

func (d *daemon) list(ctx context.Context) ([]endpoint, error) {
	out, err := d.do(ctx, http.MethodGet, "/endpoints", nil)
	return out.Endpoints, err
}

func (d *daemon) add(ctx context.Context, e endpoint) error {
	_, err := d.do(ctx, http.MethodPost, "/endpoints/add", e)
	return err
}

func (d *daemon) update(ctx context.Context, e endpoint) error {
	_, err := d.do(ctx, http.MethodPost, "/endpoints/update", e)
	return err
}

func (d *daemon) remove(ctx context.Context, name string) error {
	_, err := d.do(ctx, http.MethodPost, "/endpoints/remove", map[string]string{"name": name})
	return err
}

func (d *daemon) do(ctx context.Context, method, path string, in any) (controlResponse, error) {
	var out controlResponse
	var body bytes.Buffer
	if in != nil {
		if err := json.NewEncoder(&body).Encode(in); err != nil {
			return out, err
		}
	}
	req, err := http.NewRequestWithContext(ctx, method, "http://execonnect"+path, &body)
	if err != nil {
		return out, err
	}
	if in != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	resp, err := d.http.Do(req)
	if err != nil {
		return out, err
	}
	defer resp.Body.Close()
	if err := json.NewDecoder(resp.Body).Decode(&out); err != nil {
		return out, fmt.Errorf("%s %s: %s: %w", method, path, resp.Status, err)
	}
	if out.Error != nil {
		return out, fmt.Errorf("%s %s: %w", method, path, out.Error)
	}
	if resp.StatusCode != http.StatusOK {
		return out, fmt.Errorf("%s %s: %s", method, path, resp.Status)
	}
	return out, nil
}
