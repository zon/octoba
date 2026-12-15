{{/*
Shared labels. Chart resources carry app.kubernetes.io/managed-by: Helm and no
part-of or instance label.
*/}}
{{- define "octoba.commonLabels" -}}
app.kubernetes.io/managed-by: Helm
app.kubernetes.io/name: octoba
app.kubernetes.io/component: common
{{- end -}}

{{- define "octoba.commonSelectorLabels" -}}
app.kubernetes.io/name: octoba
app.kubernetes.io/component: common
{{- end -}}

{{/*
octoba.workflowProperties is the shared OpenAPI schema for trigger and schedule
workflow items. Each list adds its own fields.
*/}}
{{- define "octoba.workflowProperties" -}}
prompt:
  type: string
command:
  type: array
  items:
    type: string
args:
  type: array
  items:
    type: string
image:
  type: object
  required:
    - repository
  properties:
    repository:
      type: string
    tag:
      type: string
model:
  type: string
deadLetter:
  type: object
  nullable: true
  required:
    - subject
  properties:
    subject:
      type: string
    attempts:
      type: integer
      minimum: 1
ttl:
  type: string
mutex:
  type: string
out:
  type: array
  items:
    type: object
    required:
      - subject
    properties:
      subject:
        type: string
      env:
        type: string
      file:
        type: string
      default:
        type: string
      schema:
        type: string
      fanout:
        type: boolean
secrets:
  type: array
  items:
    type: object
    required:
      - name
    properties:
      name:
        type: string
      destFile:
        type: string
      destDir:
        type: string
{{- end -}}

{{- define "octoba.controllerLabels" -}}
app.kubernetes.io/managed-by: Helm
app.kubernetes.io/name: controller
app.kubernetes.io/component: controller
{{- end -}}

{{- define "octoba.controllerSelectorLabels" -}}
app.kubernetes.io/name: controller
app.kubernetes.io/component: controller
{{- end -}}

{{- define "octoba.webhooksLabels" -}}
app.kubernetes.io/managed-by: Helm
app.kubernetes.io/name: webhooks
app.kubernetes.io/component: webhooks
{{- end -}}

{{- define "octoba.webhooksSelectorLabels" -}}
app.kubernetes.io/managed-by: Helm
app.kubernetes.io/name: webhooks
app.kubernetes.io/component: webhooks
{{- end -}}

{{/*
octoba.certificateEnabled returns "true" when the webhook Certificate should be
created. auto creates it only when the cert-manager API is present.
*/}}
{{- define "octoba.certificateEnabled" -}}
{{- $webhooks := default (dict) .Values.webhooks -}}
{{- $certManager := default (dict) .Values.certManager -}}
{{- if $webhooks.enabled -}}
{{- $enabled := $certManager.enabled -}}
{{- if eq $enabled nil -}}
{{- $enabled = "auto" -}}
{{- end -}}
{{- $enabled = toString $enabled -}}
{{- if or (eq $enabled "true") (and (eq $enabled "auto") (.Capabilities.APIVersions.Has "cert-manager.io/v1")) -}}
true
{{- end -}}
{{- end -}}
{{- end -}}

{{/*
octoba.validate rejects missing and invalid values. It runs from a template
that emits no resource so helm fails before installing anything.
*/}}
{{- define "octoba.validate" -}}
{{- $nats := default (dict) .Values.nats -}}
{{- $limits := default (dict) .Values.limits -}}
{{- $image := default (dict) .Values.image -}}
{{- $certManager := default (dict) .Values.certManager -}}
{{- $webhooks := default (dict) .Values.webhooks -}}

{{- $url := required "nats.url is required" $nats.url -}}
{{- $stream := required "nats.stream is required" $nats.stream -}}
{{- $secret := required "nats.secret is required" $nats.secret -}}
{{- $payload := required "limits.natsPayload is required" $limits.natsPayload | toString -}}
{{- $repository := required "image.repository is required" $image.repository -}}
{{- $tag := required "image.tag is required" $image.tag | toString -}}
{{- $_ := $url -}}
{{- $_ = $stream -}}
{{- $_ = $secret -}}
{{- $_ = $repository -}}
{{- $_ = $tag -}}

{{- $auth := $nats.auth | default "basic" | toString -}}
{{- if not (has $auth (list "basic" "token" "credential" "nkey")) -}}
{{- fail (printf "nats.auth: invalid value %q; expected basic, token, credential, or nkey" $auth) -}}
{{- end -}}

{{- $quantityPattern := "^[+]?([0-9]+([.][0-9]+)?|[.][0-9]+)([eE][-+]?[0-9]+|[numkKMGTPE]i?)?$" -}}
{{- if not (regexMatch $quantityPattern $payload) -}}
{{- fail (printf "limits.natsPayload: invalid Kubernetes quantity %q" $payload) -}}
{{- end -}}

{{- $attempts := $limits.dispatchAttempts | toString -}}
{{- if not (regexMatch "^[1-9][0-9]*$" $attempts) -}}
{{- fail (printf "limits.dispatchAttempts: invalid positive count %q" $attempts) -}}
{{- end -}}

{{- $durationPattern := "^(0|[0-9]+([.][0-9]+)?(ns|us|µs|μs|ms|s|m|h)([0-9]+([.][0-9]+)?(ns|us|µs|μs|ms|s|m|h))*)$" -}}
{{- range $field := list "dispatchTimeout" "workflowTTL" -}}
{{- $value := index $limits $field | toString -}}
{{- if not (regexMatch $durationPattern $value) -}}
{{- fail (printf "limits.%s: invalid duration %q" $field $value) -}}
{{- end -}}
{{- end -}}

{{- $certEnabled := $certManager.enabled -}}
{{- if eq $certEnabled nil -}}
{{- $certEnabled = "auto" -}}
{{- end -}}
{{- $certEnabled = toString $certEnabled -}}
{{- if not (has $certEnabled (list "auto" "true" "false")) -}}
{{- fail (printf "certManager.enabled: invalid value %q; expected auto, true, or false" $certEnabled) -}}
{{- end -}}
{{- if and (eq $certEnabled "true") (not (.Capabilities.APIVersions.Has "cert-manager.io/v1")) -}}
{{- fail "certManager.enabled is true but the cert-manager.io/v1 API is not available; install cert-manager or set certManager.enabled to auto or false" -}}
{{- end -}}

{{- $repoNamespaces := default (list) .Values.repoNamespaces -}}
{{- if not (kindIs "slice" $repoNamespaces) -}}
{{- fail "repoNamespaces: expected a list" -}}
{{- end -}}
{{- range $index, $namespace := $repoNamespaces -}}
{{- if not (and (kindIs "string" $namespace) (ne $namespace "")) -}}
{{- fail (printf "repoNamespaces[%d]: expected a non-empty namespace name" $index) -}}
{{- end -}}
{{- end -}}

{{- if $webhooks.enabled -}}
{{- $tls := default (dict) $webhooks.tls -}}
{{- $_ = required "webhooks.tls.secret is required when webhooks.enabled is true" $tls.secret -}}
{{- $repos := default (list) $webhooks.repos -}}
{{- if not (kindIs "slice" $repos) -}}
{{- fail "webhooks.repos: expected a list" -}}
{{- end -}}
{{- $uris := list -}}
{{- range $index, $repo := $repos -}}
{{- $uri := required (printf "webhooks.repos[%d].uri is required" $index) $repo.uri | toString -}}
{{- $_ = required (printf "webhooks.repos[%d].secret is required" $index) $repo.secret -}}
{{- $normalized := regexReplaceAll "^(?i)[a-z][a-z0-9+.-]*://" $uri "" -}}
{{- $normalized = trimSuffix "/" $normalized -}}
{{- $normalized = trimSuffix ".git" $normalized -}}
{{- $normalized = lower $normalized -}}
{{- if not (regexMatch "^[^/]+/.+$" $normalized) -}}
{{- fail (printf "webhooks.repos[%d].uri: expected a host and path, got %q" $index $uri) -}}
{{- end -}}
{{- if has $normalized $uris -}}
{{- fail (printf "webhooks.repos[%d].uri: duplicate repository %q" $index $normalized) -}}
{{- end -}}
{{- $uris = append $uris $normalized -}}
{{- with $repo.events -}}
{{- if not (kindIs "slice" .) -}}
{{- fail (printf "webhooks.repos[%d].events: expected a list" $index) -}}
{{- end -}}
{{- range $event := . -}}
{{- $name := $event | toString | lower -}}
{{- if or (eq $name "") (contains "." $name) (contains "*" $name) (contains ">" $name) (regexMatch "[[:space:]]" $name) -}}
{{- fail (printf "webhooks.repos[%d].events: invalid event %q" $index $event) -}}
{{- end -}}
{{- end -}}
{{- end -}}
{{- if hasKey $repo "filters" -}}
{{- $filters := index $repo "filters" -}}
{{- if and (not (kindIs "invalid" $filters)) (not (kindIs "map" $filters)) -}}
{{- fail (printf "webhooks.repos[%d].filters: expected an object" $index) -}}
{{- end -}}
{{- if kindIs "map" $filters -}}
{{- range $listName := list "require" "reject" -}}
{{- if hasKey $filters $listName -}}
{{- $entries := index $filters $listName -}}
{{- if and (not (kindIs "invalid" $entries)) (not (kindIs "slice" $entries)) -}}
{{- fail (printf "webhooks.repos[%d].filters.%s: expected a list" $index $listName) -}}
{{- end -}}
{{- if kindIs "slice" $entries -}}
{{- range $entryIndex, $entry := $entries -}}
{{- $field := printf "webhooks.repos[%d].filters.%s[%d]" $index $listName $entryIndex -}}
{{- if not (kindIs "map" $entry) -}}
{{- fail (printf "%s: expected an object" $field) -}}
{{- end -}}
{{- $rawPath := $entry.path -}}
{{- if and (not (kindIs "invalid" $rawPath)) (not (kindIs "string" $rawPath)) -}}
{{- fail (printf "%s.path: expected a string" $field) -}}
{{- end -}}
{{- $path := $rawPath | default "" | toString -}}
{{- if eq $path "" -}}
{{- fail (printf "%s.path: required" $field) -}}
{{- end -}}
{{- range $segment := splitList "." $path -}}
{{- if eq $segment "" -}}
{{- fail (printf "%s.path: path %q has an empty segment" $field $path) -}}
{{- end -}}
{{- end -}}
{{- $values := $entry.values -}}
{{- if and (not (kindIs "invalid" $values)) (not (kindIs "slice" $values)) -}}
{{- fail (printf "%s.values: expected a list" $field) -}}
{{- end -}}
{{- if kindIs "invalid" $values -}}
{{- fail (printf "%s.values: required" $field) -}}
{{- end -}}
{{- if eq (len $values) 0 -}}
{{- fail (printf "%s.values: required" $field) -}}
{{- end -}}
{{- range $valueIndex, $value := $values -}}
{{- if not (kindIs "string" $value) -}}
{{- fail (printf "%s.values[%d]: expected a string" $field $valueIndex) -}}
{{- end -}}
{{- if eq $value "" -}}
{{- fail (printf "%s.values[%d]: value is empty" $field $valueIndex) -}}
{{- end -}}
{{- end -}}
{{- end -}}
{{- end -}}
{{- end -}}
{{- end -}}
{{- end -}}
{{- end -}}
{{- end -}}
{{- end -}}
{{- end -}}

{{/*
octoba.validateNamespaces fails when a namespace is missing. The default
namespace acts as a probe: helm template has no client and skips the check.
*/}}
{{- define "octoba.validateNamespaces" -}}
{{- if lookup "v1" "Namespace" "" "default" -}}
{{- if not (lookup "v1" "Namespace" "" .Release.Namespace) -}}
{{- fail (printf "namespace %q does not exist" .Release.Namespace) -}}
{{- end -}}
{{- range $namespace := uniq (default (list) .Values.repoNamespaces) -}}
{{- if not (lookup "v1" "Namespace" "" $namespace) -}}
{{- fail (printf "repoNamespaces: namespace %q does not exist" $namespace) -}}
{{- end -}}
{{- end -}}
{{- end -}}
{{- end -}}
