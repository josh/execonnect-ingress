# execonnect-ingress

A Kubernetes Ingress controller that publishes Services to exe.dev VMs through an [execonnect](https://github.com/boldsoftware/exe.dev/tree/main/execonnect) External Connection, and tells each Service which VM is calling. Each Ingress of its class becomes one endpoint, reachable from VMs that have a matching integration.

See exe.dev's [External Connections guide](https://exe.dev/docs/integrations-external-connections) for enrolling a connection, adding integrations and reaching endpoints from VMs.

## How it works

The controller embeds the execonnect library, so it holds the tunnel to exe.dev itself and needs no separate daemon. On every Ingress change it:

1. Lists the Ingresses whose `spec.ingressClassName` matches `--ingress-class`.
2. Turns each into an endpoint named after its single TLS host, pointing at `http://<service>.<namespace>.svc.<cluster-domain>:<port>`.
3. Publishes the full list to exe.dev, which drops any endpoint no longer on it.
4. Writes the endpoint name to the Ingress's `status.loadBalancer.ingress[].hostname` and records an Event for each change or problem.

When two Ingresses claim the same name, the older one wins and the newer one gets a `Conflict` warning Event.

Requests from the tunnel are proxied as HTTP to the Service. Host, path, query and headers pass through unchanged, except for `X-Exedev-Source-Vm`. Each request is logged with its endpoint, VM, method, path and status. Query strings are left out.

## VM identity

Every request reaches the Service with the name of the VM that sent it:

```
X-Exedev-Source-Vm: my-vm
```

The name comes from exe.dev, which attaches it to each tunnel connection. Anything the VM sends under that header is removed first, so the Service can use it to decide what each VM may do. Only trust it on traffic from this controller: anything else that can reach the Service can set it too.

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
- `spec.defaultBackend.service` names the Service and a numeric port. VMs can request any path.
- To limit the paths, list them in `spec.rules` instead: one rule without a host, whose paths all have the same backend and `pathType` `Exact` or `Prefix`. Any other path gets a 404.
- Anything else, such as a named port, is rejected with an `Invalid` warning Event.
- No TLS Secret is read; the `tls` entry only carries the name.

## Installation

The controller needs an enrolled External Connection. Enroll once with the upstream `execonnect` binary, on any machine:

```bash
execonnect --state-dir ./state serve &
execonnect --state-dir ./state enroll ect_...
kill %1
```

Install the chart, then copy `state/state.json` onto its PersistentVolumeClaim as `state/state.json`, owned by user 65532 with mode 0600. The pod restarts until the file is there. Only one connector may use an enrollment at a time, so delete the local copy.

```bash
helm install execonnect ./charts/execonnect-ingress \
 --namespace execonnect --create-namespace
```

Then create Ingresses of class `execonnect` and add a `--no-auth` or authenticated http-proxy integration for each endpoint on exe.dev.

## Configuration

| Value                                        | Description                                           | Default              |
| -------------------------------------------- | ----------------------------------------------------- | -------------------- |
| `image.repository`                           | Controller image repository                           | `execonnect-ingress` |
| `image.tag`                                  | Controller image tag (chart `appVersion`)             | `""`                 |
| `image.pullPolicy`                           | Controller image pull policy                          | `IfNotPresent`       |
| `controller.clusterDomain`                   | Cluster DNS domain for backend Service URLs           | `cluster.local`      |
| `ingressClass.create`                        | Create the IngressClass                               | `true`               |
| `ingressClass.name`                          | IngressClass name the controller serves               | `execonnect`         |
| `ingressClass.default`                       | Mark the IngressClass as the cluster default          | `false`              |
| `persistence.existingClaim`                  | Use an existing claim for the enrollment              | `""`                 |
| `persistence.storageClassName`               | StorageClass for the created claim                    | `""`                 |
| `persistence.accessModes`                    | Access modes for the created claim                    | `[ReadWriteOnce]`    |
| `persistence.size`                           | Size of the created claim                             | `1Gi`                |
| `serviceAccount.create`                      | Create a ServiceAccount                               | `true`               |
| `serviceAccount.name`                        | ServiceAccount name override                          | `""`                 |
| `podAnnotations`                             | Pod annotations, such as scrape hints                 | `{}`                 |
| `networkPolicy.ingress.enabled`              | Manage ingress to the pod                             | `false`              |
| `networkPolicy.ingress.rules`                | Kubernetes ingress rules                              | `[]`                 |
| `networkPolicy.egress.enabled`               | Manage egress from the pod                            | `false`              |
| `networkPolicy.egress.dns.enabled`           | Allow DNS resolution                                  | `true`               |
| `networkPolicy.egress.dns.to`                | Peers for the DNS rule (any if empty)                 | `[]`                 |
| `networkPolicy.egress.kubeApiServer.enabled` | Allow the Kubernetes API                              | `true`               |
| `networkPolicy.egress.kubeApiServer.hosts`   | API server addresses                                  | `[]`                 |
| `networkPolicy.egress.kubeApiServer.port`    | API server port                                       | `6443`               |
| `networkPolicy.egress.internet.enabled`      | Allow any address, for the exe.dev tunnel             | `true`               |
| `networkPolicy.egress.rules`                 | Additional raw egress rules, such as backend Services | `[]`                 |
| `resources`                                  | Controller container resources                        | see `values.yaml`    |

## Flags

| Flag                          | Default                     | Description                                 |
| ----------------------------- | --------------------------- | ------------------------------------------- |
| `--state-dir`                 | `/var/lib/execonnect/state` | Directory holding the execonnect enrollment |
| `--ingress-class`             | `execonnect`                | `ingressClassName` this controller serves   |
| `--cluster-domain`            | `cluster.local`             | Cluster DNS domain for backend Service URLs |
| `--metrics-bind-address`      | `:8080`                     | Address for the metrics endpoint            |
| `--health-probe-bind-address` | `:8081`                     | Address for `/healthz` and `/readyz`        |

`execonnect-ingress version` prints the version and exits. `/readyz` fails until exe.dev has first configured the tunnel.

## Metrics

Served on `--metrics-bind-address` at `/metrics`, beside the controller-runtime defaults:

- `execonnect_connected`: whether the control connection to exe.dev is up.
- `execonnect_endpoints`: endpoints published to exe.dev.
- `execonnect_ingress_published{namespace,ingress}`: whether the Ingress's endpoint is published.
- `execonnect_requests_total{endpoint,vm,code}`: requests from VMs. Code 499 means the VM gave up before the Service answered.
- `execonnect_ingress_build_info`: version and build details.

## Network policy

Network policy is disabled by default. Ingress and egress are controlled independently; enabling a direction with no rules denies all traffic in that direction. Nothing needs to reach the pod except a metrics scraper.

Egress is described as peers:

- **`kubeApiServer`**: TCP to the API server addresses. The default port is **6443, not 443**, because policies are typically evaluated after the `kubernetes` Service has been DNAT'd. Enabling it without `hosts` fails the render.
- **`internet`**: any address, for the tunnel to exe.dev. Disable it and use `rules` to narrow it.
- **`dns`**: UDP and TCP port 53, restricted with `dns.to` if set.

The controller also connects to every backend Service it publishes. Add a rule for each with `networkPolicy.egress.rules`, and allow the pod on the backends' own policies.
