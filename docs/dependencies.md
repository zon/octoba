# Dependencies

## Held Back Dependencies

### k8s.io/apimachinery v0.37.4

- Hold `k8s.io/apimachinery` at `v0.37.4`
- Why: `v0.38.0` targets Kubernetes v0.38, but `sigs.k8s.io/controller-runtime v0.25.3` supports Kubernetes v0.37. The repository also uses `k8s.io/api` and `k8s.io/client-go` at `v0.37.4`
- Lift when: `sigs.k8s.io/controller-runtime` supports Kubernetes v0.38
- Version is set in: `go.mod`
