# execonnect-ingress

A Kubernetes Ingress controller that publishes Services to exe.dev VMs through an [execonnect](https://github.com/boldsoftware/exe.dev/tree/main/execonnect) daemon. Each Ingress of its class becomes one endpoint of the daemon's External Connection, reachable from VMs that have a matching integration.

See exe.dev's [External Connections guide](https://exe.dev/docs/integrations-external-connections) for enrolling a connection, adding integrations and reaching endpoints from VMs.

## How it works

The controller runs beside the execonnect daemon in one pod and drives the daemon's control API over a Unix socket on a shared volume. On every Ingress change, and every `--resync-interval` to undo drift, it:

1. Lists the Ingresses whose `spec.ingressClassName` matches `--ingress-class`.
2. Turns each into an endpoint named after its single TLS host, pointing at `http://<service>.<namespace>.svc.<cluster-domain>:<port>`.
3. Adds or updates endpoints that differ, and with `--prune` removes endpoints that no Ingress claims. The controller owns every endpoint of its daemon.
4. Writes the endpoint name to the Ingress's `status.loadBalancer.ingress[].hostname` and records an Event for each change or problem.

When two Ingresses claim the same name, the older one wins and the newer one gets a `Conflict` warning Event.

## Ingress contract

```yaml
apiVersion: networking.k8s.io/v1
kind: Ingress
metadata:
  name: git
  namespace: git
spec:
  ingressClassName: execonnect
  tls:
    - hosts:
        - git
  defaultBackend:
    service:
      name: git
      port:
        number: 3000
```

- `spec.tls` lists exactly one host, a lowercase DNS label. It is the endpoint name.
- `spec.defaultBackend.service` names the Service and a numeric port. Named ports and `spec.rules` are rejected with an `Invalid` warning Event.
- No TLS Secret is read; the `tls` entry only carries the name.

## Installation

The chart runs the daemon and the controller in one Deployment, with a PersistentVolumeClaim for the daemon's state.

exe.dev does not publish a container image for the daemon, so build one and pass it as `daemon.image.repository`. The chart starts it with `--state-dir /var/lib/execonnect/state --socket <socketPath> serve`, appended after the image's entrypoint. If your image's entrypoint is not the `execonnect` binary, set `daemon.command`.

```bash
helm install execonnect ./charts/execonnect-ingress \
 --namespace execonnect --create-namespace \
 --set daemon.image.repository=registry.example.com/execonnect \
 --set daemon.image.tag=0.14.0
```

Enroll the daemon once, as the External Connections guide describes, so its state lands on the claim at `/var/lib/execonnect/state`. Then create Ingresses of class `execonnect` and add a `--no-auth` or authenticated http-proxy integration for each endpoint on exe.dev.

## Configuration

| Value                                        | Description                                           | Default                                |
| -------------------------------------------- | ----------------------------------------------------- | -------------------------------------- |
| `image.repository`                           | Controller image repository                           | `ghcr.io/josh/execonnect-ingress`      |
| `image.tag`                                  | Controller image tag (chart `appVersion`)             | `""`                                   |
| `image.pullPolicy`                           | Controller image pull policy                          | `IfNotPresent`                         |
| `daemon.image.repository`                    | execonnect daemon image repository (required)         | `""`                                   |
| `daemon.image.tag`                           | Daemon image tag, appended when set                   | `""`                                   |
| `daemon.image.pullPolicy`                    | Daemon image pull policy                              | `IfNotPresent`                         |
| `daemon.command`                             | Override the daemon image's entrypoint                | `[]`                                   |
| `daemon.extraArgs`                           | Extra arguments after `serve`                         | `[]`                                   |
| `daemon.resources`                           | Daemon container resources                            | see `values.yaml`                      |
| `socketPath`                                 | Control socket, under `/run/execonnect`               | `/run/execonnect/control/control.sock` |
| `controller.prune`                           | Remove endpoints that no Ingress claims               | `true`                                 |
| `controller.resyncInterval`                  | How often to restore drifted endpoints                | `5m`                                   |
| `controller.clusterDomain`                   | Cluster DNS domain for backend Service URLs           | `cluster.local`                        |
| `ingressClass.create`                        | Create the IngressClass                               | `true`                                 |
| `ingressClass.name`                          | IngressClass name the controller serves               | `execonnect`                           |
| `ingressClass.default`                       | Mark the IngressClass as the cluster default          | `false`                                |
| `persistence.existingClaim`                  | Use an existing claim for daemon state                | `""`                                   |
| `persistence.storageClassName`               | StorageClass for the created claim                    | `""`                                   |
| `persistence.accessModes`                    | Access modes for the created claim                    | `[ReadWriteOnce]`                      |
| `persistence.size`                           | Size of the created claim                             | `1Gi`                                  |
| `serviceAccount.create`                      | Create a ServiceAccount                               | `true`                                 |
| `serviceAccount.name`                        | ServiceAccount name override                          | `""`                                   |
| `podAnnotations`                             | Pod annotations, such as scrape hints                 | `{}`                                   |
| `networkPolicy.ingress.enabled`              | Manage ingress to the pod                             | `false`                                |
| `networkPolicy.ingress.rules`                | Kubernetes ingress rules                              | `[]`                                   |
| `networkPolicy.egress.enabled`               | Manage egress from the pod                            | `false`                                |
| `networkPolicy.egress.dns.enabled`           | Allow DNS resolution                                  | `true`                                 |
| `networkPolicy.egress.dns.to`                | Peers for the DNS rule (any if empty)                 | `[]`                                   |
| `networkPolicy.egress.kubeApiServer.enabled` | Allow the Kubernetes API                              | `true`                                 |
| `networkPolicy.egress.kubeApiServer.hosts`   | API server addresses                                  | `[]`                                   |
| `networkPolicy.egress.kubeApiServer.port`    | API server port                                       | `6443`                                 |
| `networkPolicy.egress.internet.enabled`      | Allow any address, for the daemon's exe.dev tunnel    | `true`                                 |
| `networkPolicy.egress.rules`                 | Additional raw egress rules, such as backend Services | `[]`                                   |
| `resources`                                  | Controller container resources                        | see `values.yaml`                      |

## Flags

| Flag                          | Default                                | Description                                 |
| ----------------------------- | -------------------------------------- | ------------------------------------------- |
| `--socket`                    | `/run/execonnect/control/control.sock` | execonnect daemon control socket            |
| `--ingress-class`             | `execonnect`                           | `ingressClassName` this controller serves   |
| `--prune`                     | `true`                                 | Remove endpoints that no Ingress claims     |
| `--resync-interval`           | `5m`                                   | How often to restore drifted endpoints      |
| `--cluster-domain`            | `cluster.local`                        | Cluster DNS domain for backend Service URLs |
| `--metrics-bind-address`      | `:8080`                                | Address for the metrics endpoint            |
| `--health-probe-bind-address` | `:8081`                                | Address for `/healthz` and `/readyz`        |

`execonnect-ingress version` prints the version and exits. `/readyz` fails while the daemon's control API is unreachable.

## Metrics

Served on `--metrics-bind-address` at `/metrics`, beside the controller-runtime defaults:

- `execonnect_connected`: whether the daemon's control connection to exe.dev is up.
- `execonnect_endpoints`: endpoints the daemon publishes.
- `execonnect_ingress_published{namespace,ingress}`: whether the Ingress's endpoint is published.
- `execonnect_ingress_build_info`: version and build details.

## Network policy

Network policy is disabled by default. Ingress and egress are controlled independently; enabling a direction with no rules denies all traffic in that direction. Nothing needs to reach the pod except a metrics scraper.

Egress is described as peers:

- **`kubeApiServer`**: TCP to the API server addresses. The default port is **6443, not 443**, because policies are typically evaluated after the `kubernetes` Service has been DNAT'd. Enabling it without `hosts` fails the render.
- **`internet`**: any address, for the daemon's connection to exe.dev. Disable it and use `rules` to narrow it.
- **`dns`**: UDP and TCP port 53, restricted with `dns.to` if set.

The daemon also connects to every backend Service it publishes. Add a rule for each with `networkPolicy.egress.rules`, and allow the pod on the backends' own policies.

The control API has no authentication. The socket lives on a memory-backed volume shared only by the two containers.
