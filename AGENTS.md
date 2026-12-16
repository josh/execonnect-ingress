# AGENTS.md

Kubernetes Ingress controller that publishes Services as endpoints of an exe.dev execonnect daemon.

## Tech Stack

- Go (see go.mod for current version)
- controller-runtime and client-go
- Prometheus client_golang for metrics
- Helm chart under `charts/execonnect-ingress`

## Project Structure

- `main.go` - Flags, manager setup, `version` subcommand
- `controller.go` - Reconciler that maps Ingresses to endpoints
- `daemon.go` - Client for the daemon's control API over a Unix socket
- `metrics.go` - Prometheus metrics
- `Dockerfile` - Static build on scratch
- `charts/execonnect-ingress` - Deployment of the daemon and the controller together

## Before committing

- `gofmt -l .` prints nothing
- `go vet ./...`
- `go test ./...`
- `helm lint ./charts/execonnect-ingress --set daemon.image.repository=example.com/execonnect`

## Boundaries

- The controller owns every endpoint of its daemon; keep pruning exclusive.
- Keep comments concise. Only add them when they clarify non-obvious logic.
