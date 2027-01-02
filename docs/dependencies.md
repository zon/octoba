# Dependencies

## Held Back Dependencies

### k8s.io/api

- Hold at v0.37.4 in `go.mod`.
- Why: `sigs.k8s.io/controller-runtime` v0.25.3 and `helm.sh/helm/v4` v4.3.3 require `k8s.io/*` v0.37. `k8s.io/api` v0.38 requires `k8s.io/apimachinery` v0.38.
- Lift the hold when controller-runtime and Helm support Kubernetes v0.38 and all `k8s.io/*` modules in `go.mod` can update together.

### k8s.io/apimachinery

- Hold at v0.37.4 in `go.mod`.
- Why: `sigs.k8s.io/controller-runtime` v0.25.3 and `helm.sh/helm/v4` v4.3.3 require `k8s.io/*` v0.37. `k8s.io/apimachinery` v0.38 targets Kubernetes v0.38.
- Lift the hold when controller-runtime and Helm support Kubernetes v0.38 and all `k8s.io/*` modules in `go.mod` can update together.

### k8s.io/client-go

- Hold at v0.37.4 in `go.mod`.
- Why: `sigs.k8s.io/controller-runtime` v0.25.3 and `helm.sh/helm/v4` v4.3.3 require `k8s.io/*` v0.37. `k8s.io/client-go` v0.38 requires `k8s.io/api` v0.38 and `k8s.io/apimachinery` v0.38.
- Lift the hold when controller-runtime and Helm support Kubernetes v0.38 and all `k8s.io/*` modules in `go.mod` can update together.
