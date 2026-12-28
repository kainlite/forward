# forward

A small Kubernetes operator that makes private TCP and UDP endpoints reachable through a pod. For each
`MapPort` resource it runs a [socat](http://www.dest-unreach.org/socat/) pod that listens on a port and
forwards it to a host that the cluster can reach, such as a database in a private subnet. You then connect
to the pod, usually with `kubectl port-forward`.

It is the example project of the blog post
[Cloud native applications with kubebuilder and kind](https://segfault.pw/blog/cloud_native_applications_with_kubebuilder_and_kind_aka_kubernetes_operators).
The idea comes from [kubernetes/kubernetes#72597](https://github.com/kubernetes/kubernetes/issues/72597).

## Usage

```yaml
apiVersion: forward.redbeard.team/v1alpha1
kind: MapPort
metadata:
  name: privatedb
spec:
  host: 10.244.0.8
  port: 5432
  protocol: tcp
  liveness_probe: true
```

```sh
kubectl get mapport privatedb
kubectl port-forward pod/forward-privatedb-pod 5432:5432
```

`kubectl port-forward` only supports TCP. For UDP, connect to the pod IP from inside the cluster.

| Field            | Required | Description                                                               |
| ---------------- | -------- | ------------------------------------------------------------------------- |
| `host`           | yes      | DNS name or IPv4 address to forward to. IPv6 addresses are not supported. |
| `port`           | yes      | Port on the host. The pod listens on the same port.                       |
| `protocol`       | yes      | `tcp` or `udp`, case-insensitive.                                         |
| `liveness_probe` | no       | Restart the forwarder when the target stops responding. Default `false`.  |

The pod is named `forward-<name>-pod`, has the label `app: <name>` and is deleted with the `MapPort`.
Names are limited to 63 characters. Changing the spec replaces the pod, which drops open connections.

`status.phase` follows the pod:

- `PENDING`: the pod does not exist yet or is not ready.
- `RUNNING`: the forwarder is running. This says nothing about the target unless `liveness_probe` is on.
- `FAILED`: the pod terminated, for example because it was evicted. Delete the pod to start a new one.

If a `MapPort` stays `PENDING`, check the pod and the operator logs. The operator does not take over an
existing pod that has the same name.

## Security

Anyone who can reach the pod can reach the target through it, without extra authentication. Anyone who can
create a `MapPort` can open such a path to any host that the cluster can reach. Limit who can create them
and add network policies where needed.

The forwarding pods run as a non-root user with no capabilities, a read-only file system and no service
account token, so they are allowed in namespaces that enforce the `restricted` pod security standard.

## Installation

There is no published image for this version, so build and push your own:

```sh
make docker-build docker-push IMG=<registry>/forward:<tag>
make deploy IMG=<registry>/forward:<tag>
```

`make deploy` uses the current `kubectl` context. Remove everything with `make undeploy`, which also deletes
all `MapPort` resources.

### Moving from the `Map` resource

Earlier versions used `kind: Map` in `forward.techsquad.rocks/v1beta1`. The spec fields are the same, but
there is no automatic conversion: recreate each resource as a `MapPort`, then remove the old operator.

## Development

You need Go 1.27 and Docker, plus [kind](https://kind.sigs.k8s.io/) for the e2e tests. Other tools are
downloaded to `bin/`.

```sh
make test       # unit tests, and integration tests against a local API server
make test-e2e   # deploys to a temporary kind cluster and forwards real traffic
make lint
make help       # all targets
```

The e2e tests use their own kubeconfig and do not touch your current context. After a failed run, the cluster
is kept for debugging. Remove it with `make cleanup-test-e2e`.

After changing `api/v1alpha1`, run `make manifests generate`.

## License

Apache License 2.0, see [LICENSE](LICENSE).
