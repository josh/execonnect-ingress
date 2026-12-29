# AGENTS.md

Kubernetes Ingress controller that publishes Services as endpoints of an exe.dev execonnect External Connection.

## Tech Stack

- Go (see go.mod for current version)
- controller-runtime and client-go
- The execonnect library, which runs the tunnel to exe.dev in process
- Prometheus client_golang for metrics
- Helm chart under `charts/execonnect-ingress`

## Project Structure

- `main.go` - Flags, manager setup, `version` subcommand
- `controller.go` - Reconciler that maps Ingresses to endpoints
- `route.go` - The paths an Ingress allows, and how requests match them
- `connector.go` - Runs the tunnel and publishes the endpoint list
- `proxy.go` - HTTP proxy between the tunnel and Services; sets `X-Exedev-Source-Vm`
- `metrics.go` - Prometheus metrics
- `Dockerfile` - Static build on scratch
- `charts/execonnect-ingress` - Deployment of the controller

## Before committing

- `gofmt -l .` prints nothing
- `go vet ./...`
- `go test ./...`
- `helm lint ./charts/execonnect-ingress`

## Boundaries

- The controller owns every endpoint of its External Connection.
- Backends trust `X-Exedev-Source-Vm`. Never forward a value the client sent.
- Keep comments concise. Only add them when they clarify non-obvious logic.
