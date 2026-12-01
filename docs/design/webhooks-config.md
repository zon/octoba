# Webhooks Config

Config controls what events the webhooks gateway will relay. Filtered events still result in a 202 response.  

```yaml
repos:
- uri: string
  events: [string]
```

`uri` is the host and path of the repo. `github.com/zon/octoba` for example.