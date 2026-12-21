# Dependencies

## Held Back Dependencies

### k8s.io/client-go

- Hold `k8s.io/client-go`, `k8s.io/api`, and `k8s.io/apimachinery` at v0.37.4
- Why: `sigs.k8s.io/controller-runtime` v0.25.3 is the latest release and supports k8s.io modules v0.37, not v0.38. v0.38 needs controller-runtime v0.26, which is not released
- Lift the hold: When controller-runtime v0.26 is released and the project moves to it
- Set in: `go.mod`
