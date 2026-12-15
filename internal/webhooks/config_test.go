package webhooks

import (
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
)

func TestLoadAcceptsValidConfig(t *testing.T) {
	tests := []struct {
		name      string
		contents  string
		wantTLS   string
		wantRepos []Repo
	}{
		{
			name: "normalizes URI and events",
			contents: `tls:
  secret: octoba-webhooks-tls
repos:
  - uri: HTTPS://GitHub.com/Zon/Octoba.git/
    secret: octoba-webhooks
    events:
      - Push
      - push
      - Issues
`,
			wantTLS: "octoba-webhooks-tls",
			wantRepos: []Repo{
				{
					URI:    "github.com/zon/octoba",
					Secret: "octoba-webhooks",
					Events: []string{"push", "issues"},
				},
			},
		},
		{
			name: "defaults events to empty",
			contents: `tls:
  secret: octoba-webhooks-tls
repos:
  - uri: github.com/zon/octoba
    secret: octoba-webhooks
`,
			wantTLS: "octoba-webhooks-tls",
			wantRepos: []Repo{
				{
					URI:    "github.com/zon/octoba",
					Secret: "octoba-webhooks",
					Events: []string{},
				},
			},
		},
		{
			name: "keeps a nested repo path",
			contents: `tls:
  secret: octoba-webhooks-tls
repos:
  - uri: https://gitlab.com/group/subgroup/project.git
    secret: gitlab
    events: [push]
`,
			wantTLS: "octoba-webhooks-tls",
			wantRepos: []Repo{
				{
					URI:    "gitlab.com/group/subgroup/project",
					Secret: "gitlab",
					Events: []string{"push"},
				},
			},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			path := writeConfig(t, tt.contents)

			config, err := Load(path)
			if err != nil {
				t.Fatalf("Load() error = %v", err)
			}
			if config.File != path {
				t.Errorf("File = %q, want %q", config.File, path)
			}
			if config.TLS.Secret != tt.wantTLS {
				t.Errorf("TLS.Secret = %q, want %q", config.TLS.Secret, tt.wantTLS)
			}
			if !reflect.DeepEqual(config.Repos, tt.wantRepos) {
				t.Errorf("Repos = %#v, want %#v", config.Repos, tt.wantRepos)
			}
		})
	}
}

func TestLoadRejectsInvalidConfig(t *testing.T) {
	tests := []struct {
		name      string
		contents  string
		wantField string
		contains  []string
	}{
		{
			name: "missing TLS secret",
			contents: `repos:
  - uri: github.com/zon/octoba
    secret: octoba-webhooks
`,
			wantField: "tls.secret",
			contains:  []string{"required"},
		},
		{
			name: "missing repos",
			contents: `tls:
  secret: octoba-webhooks-tls
`,
			wantField: "repos",
			contains:  []string{"required"},
		},
		{
			name: "empty repos",
			contents: `tls:
  secret: octoba-webhooks-tls
repos: []
`,
			wantField: "repos",
			contains:  []string{"required"},
		},
		{
			name: "missing repo URI",
			contents: `tls:
  secret: octoba-webhooks-tls
repos:
  - secret: octoba-webhooks
`,
			wantField: "repos[0].uri",
			contains:  []string{"required"},
		},
		{
			name: "missing repo secret",
			contents: `tls:
  secret: octoba-webhooks-tls
repos:
  - uri: github.com/zon/octoba
`,
			wantField: "repos[0].secret",
			contains:  []string{"required"},
		},
		{
			name: "repo secret with path traversal",
			contents: `tls:
  secret: octoba-webhooks-tls
repos:
  - uri: github.com/zon/octoba
    secret: ../../other
`,
			wantField: "repos[0].secret",
			contains:  []string{"invalid secret name", "../../other"},
		},
		{
			name: "repo secret with slash",
			contents: `tls:
  secret: octoba-webhooks-tls
repos:
  - uri: github.com/zon/octoba
    secret: group/hook
`,
			wantField: "repos[0].secret",
			contains:  []string{"invalid secret name", "group/hook"},
		},
		{
			name: "repo secret with dot segment",
			contents: `tls:
  secret: octoba-webhooks-tls
repos:
  - uri: github.com/zon/octoba
    secret: "."
`,
			wantField: "repos[0].secret",
			contains:  []string{"invalid secret name", "."},
		},
		{
			name: "URI without host",
			contents: `tls:
  secret: octoba-webhooks-tls
repos:
  - uri: https:///zon/octoba
    secret: octoba-webhooks
`,
			wantField: "repos[0].uri",
			contains:  []string{"missing host"},
		},
		{
			name: "URI without path",
			contents: `tls:
  secret: octoba-webhooks-tls
repos:
  - uri: github.com
    secret: octoba-webhooks
`,
			wantField: "repos[0].uri",
			contains:  []string{"missing path"},
		},
		{
			name: "duplicate normalized URI",
			contents: `tls:
  secret: octoba-webhooks-tls
repos:
  - uri: github.com/zon/octoba
    secret: first
  - uri: https://github.com/zon/octoba.git
    secret: second
`,
			wantField: "repos[1].uri",
			contains:  []string{"duplicate", "github.com/zon/octoba"},
		},
		{
			name: "empty event",
			contents: `tls:
  secret: octoba-webhooks-tls
repos:
  - uri: github.com/zon/octoba
    secret: octoba-webhooks
    events: [""]
`,
			wantField: "repos[0].events[0]",
			contains:  []string{"empty"},
		},
		{
			name: "event with dot",
			contents: `tls:
  secret: octoba-webhooks-tls
repos:
  - uri: github.com/zon/octoba
    secret: octoba-webhooks
    events: [pull_request.opened]
`,
			wantField: "repos[0].events[0]",
			contains:  []string{"pull_request.opened"},
		},
		{
			name: "event with star",
			contents: `tls:
  secret: octoba-webhooks-tls
repos:
  - uri: github.com/zon/octoba
    secret: octoba-webhooks
    events: ["*"]
`,
			wantField: "repos[0].events[0]",
			contains:  []string{"dot, wildcard, or greater-than"},
		},
		{
			name: "event with greater-than sign",
			contents: `tls:
  secret: octoba-webhooks-tls
repos:
  - uri: github.com/zon/octoba
    secret: octoba-webhooks
    events: [">"]
`,
			wantField: "repos[0].events[0]",
			contains:  []string{"dot, wildcard, or greater-than"},
		},
		{
			name: "event with whitespace",
			contents: `tls:
  secret: octoba-webhooks-tls
repos:
  - uri: github.com/zon/octoba
    secret: octoba-webhooks
    events: ["pull request"]
`,
			wantField: "repos[0].events[0]",
			contains:  []string{"whitespace"},
		},
		{
			name: "unknown repo field",
			contents: `tls:
  secret: octoba-webhooks-tls
repos:
  - uri: github.com/zon/octoba
    secret: octoba-webhooks
    event: [push]
`,
			wantField: "",
			contains:  []string{"parse config", "field event not found"},
		},
		{
			name: "unknown filter field",
			contents: `tls:
  secret: octoba-webhooks-tls
repos:
  - uri: github.com/zon/octoba
    secret: octoba-webhooks
    filters:
      requrie:
        - path: ref
          values: [refs/heads/main]
`,
			wantField: "",
			contains:  []string{"parse config", "field requrie not found"},
		},
		{
			name: "invalid YAML",
			contents: `tls: [unclosed
`,
			wantField: "",
			contains:  []string{"parse config"},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			path := writeConfig(t, tt.contents)

			_, err := Load(path)
			if err == nil {
				t.Fatal("Load() error = nil, want an error")
			}

			var configErr *Error
			if !errors.As(err, &configErr) {
				t.Fatalf("Load() error = %T %v, want *Error", err, err)
			}
			if configErr.File != path {
				t.Errorf("error file = %q, want %q", configErr.File, path)
			}
			if configErr.Field != tt.wantField {
				t.Errorf("error field = %q, want %q", configErr.Field, tt.wantField)
			}
			for _, value := range tt.contains {
				if !strings.Contains(err.Error(), value) {
					t.Errorf("error %q does not contain %q", err, value)
				}
			}
		})
	}
}

func TestLoadFilters(t *testing.T) {
	tests := []struct {
		name      string
		filters   string
		want      *Filters
		wantField string
		contains  []string
	}{
		{
			name: "valid filters",
			filters: `    filters:
      require:
        - path: ref
          values: [refs/heads/main]
      reject:
        - path: sender.login
          values: ["dependabot[bot]", "renovate[bot]"]
`,
			want: &Filters{
				Require: []Filter{
					{Path: "ref", Values: []string{"refs/heads/main"}},
				},
				Reject: []Filter{
					{Path: "sender.login", Values: []string{"dependabot[bot]", "renovate[bot]"}},
				},
			},
		},
		{
			name: "omitted filters",
			want: &Filters{},
		},
		{
			name: "empty filters object",
			filters: `    filters: {}
`,
			want: &Filters{},
		},
		{
			name: "empty lists",
			filters: `    filters:
      require: []
      reject: []
`,
			want: &Filters{Require: []Filter{}, Reject: []Filter{}},
		},
		{
			name: "missing path",
			filters: `    filters:
      require:
        - values: [refs/heads/main]
`,
			wantField: "repos[0].filters.require[0].path",
			contains:  []string{"required"},
		},
		{
			name: "empty path",
			filters: `    filters:
      require:
        - path: ""
          values: [refs/heads/main]
`,
			wantField: "repos[0].filters.require[0].path",
			contains:  []string{"required"},
		},
		{
			name: "empty path segment",
			filters: `    filters:
      require:
        - path: sender..login
          values: [dependabot]
`,
			wantField: "repos[0].filters.require[0].path",
			contains:  []string{"empty segment"},
		},
		{
			name: "missing values",
			filters: `    filters:
      require:
        - path: ref
`,
			wantField: "repos[0].filters.require[0].values",
			contains:  []string{"required"},
		},
		{
			name: "empty values",
			filters: `    filters:
      require:
        - path: ref
          values: []
`,
			wantField: "repos[0].filters.require[0].values",
			contains:  []string{"required"},
		},
		{
			name: "empty value string",
			filters: `    filters:
      require:
        - path: ref
          values: [refs/heads/main, ""]
`,
			wantField: "repos[0].filters.require[0].values[1]",
			contains:  []string{"empty"},
		},
		{
			name: "invalid reject entry",
			filters: `    filters:
      reject:
        - path: .sender
          values: [bot]
`,
			wantField: "repos[0].filters.reject[0].path",
			contains:  []string{"empty segment"},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			contents := `tls:
  secret: octoba-webhooks-tls
repos:
  - uri: github.com/zon/octoba
    secret: octoba-webhooks
` + tt.filters
			path := writeConfig(t, contents)

			config, err := Load(path)
			if tt.wantField != "" {
				if err == nil {
					t.Fatal("Load() error = nil, want an error")
				}

				var configErr *Error
				if !errors.As(err, &configErr) {
					t.Fatalf("Load() error = %T %v, want *Error", err, err)
				}
				if configErr.File != path {
					t.Errorf("error file = %q, want %q", configErr.File, path)
				}
				if configErr.Field != tt.wantField {
					t.Errorf("error field = %q, want %q", configErr.Field, tt.wantField)
				}
				for _, value := range tt.contains {
					if !strings.Contains(err.Error(), value) {
						t.Errorf("error %q does not contain %q", err, value)
					}
				}
				return
			}

			if err != nil {
				t.Fatalf("Load() error = %v", err)
			}
			if got := config.Repos[0].Filters; !reflect.DeepEqual(got, *tt.want) {
				t.Errorf("Filters = %#v, want %#v", got, *tt.want)
			}
		})
	}
}

func TestNormalizeURI(t *testing.T) {
	tests := []struct {
		name    string
		uri     string
		want    string
		wantErr string
	}{
		{
			name: "host and path",
			uri:  "github.com/zon/octoba",
			want: "github.com/zon/octoba",
		},
		{
			name: "scheme and trailing slash",
			uri:  "HTTPS://GitHub.com/Zon/Octoba/",
			want: "github.com/zon/octoba",
		},
		{
			name: "git suffix",
			uri:  "https://github.com/zon/octoba.git/",
			want: "github.com/zon/octoba",
		},
		{
			name: "nested path",
			uri:  "https://github.com/zon/group/octoba.git",
			want: "github.com/zon/group/octoba",
		},
		{
			name: "git suffix after slash",
			uri:  "https://github.com/zon/octoba/.git",
			want: "github.com/zon/octoba",
		},
		{
			name:    "missing host",
			uri:     "https:///zon/octoba",
			wantErr: "missing host",
		},
		{
			name:    "missing path",
			uri:     "https://github.com/",
			wantErr: "missing path",
		},
		{
			name:    "malformed scheme",
			uri:     "github.com/x://github.com/zon/octoba",
			wantErr: "malformed scheme",
		},
		{
			name:    "stray scheme separator",
			uri:     "https://github.com/zon/octoba/url://x",
			wantErr: "malformed scheme",
		},
		{
			name:    "missing scheme slash",
			uri:     "https:/github.com/zon/octoba",
			wantErr: "invalid host",
		},
		{
			name:    "host with trailing colon",
			uri:     "github.com:/zon/octoba",
			wantErr: "invalid host",
		},
		{
			name:    "host with whitespace",
			uri:     "github.com /zon/octoba",
			wantErr: "invalid host",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, err := normalizeURI(tt.uri)
			if tt.wantErr != "" {
				if err == nil || !strings.Contains(err.Error(), tt.wantErr) {
					t.Fatalf("normalizeURI(%q) error = %v, want %q", tt.uri, err, tt.wantErr)
				}
				return
			}
			if err != nil {
				t.Fatalf("normalizeURI(%q) error = %v", tt.uri, err)
			}
			if got != tt.want {
				t.Errorf("normalizeURI(%q) = %q, want %q", tt.uri, got, tt.want)
			}
		})
	}
}

func TestLoadConfigMap(t *testing.T) {
	valid := `tls:
  secret: octoba-webhooks-tls
repos:
  - uri: github.com/zon/octoba
    secret: octoba-webhooks
    events: [push]
`
	tests := []struct {
		name      string
		configMap *corev1.ConfigMap
		wantTLS   string
		wantErr   []string
	}{
		{
			name:      "valid config",
			configMap: configMapWith(configMapKeyData(valid)),
			wantTLS:   "octoba-webhooks-tls",
		},
		{
			name:    "missing ConfigMap",
			wantErr: []string{ConfigMapName, "nil"},
		},
		{
			name:      "missing key",
			configMap: configMapWith(map[string]string{"other": valid}),
			wantErr:   []string{ConfigMapKey, "missing key"},
		},
		{
			name:      "invalid field",
			configMap: configMapWith(configMapKeyData("repos:\n  - uri: github.com/zon/octoba\n    secret: hook\n")),
			wantErr:   []string{ConfigMapKey, "tls.secret", "required"},
		},
		{
			name:      "invalid YAML",
			configMap: configMapWith(configMapKeyData("tls: [unclosed\n")),
			wantErr:   []string{ConfigMapKey, "parse config"},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			config, err := LoadConfigMap(tt.configMap)

			if len(tt.wantErr) > 0 {
				if err == nil {
					t.Fatalf("LoadConfigMap() error = nil, want an error containing %v", tt.wantErr)
				}
				for _, part := range tt.wantErr {
					if !strings.Contains(err.Error(), part) {
						t.Errorf("error = %q, want it to contain %q", err, part)
					}
				}
				return
			}
			if err != nil {
				t.Fatalf("LoadConfigMap() error = %v", err)
			}
			if config.TLS.Secret != tt.wantTLS {
				t.Errorf("TLS.Secret = %q, want %q", config.TLS.Secret, tt.wantTLS)
			}
			if len(config.Repos) != 1 || config.Repos[0].URI != "github.com/zon/octoba" {
				t.Errorf("Repos = %#v, want the ConfigMap config", config.Repos)
			}
		})
	}
}

func configMapKeyData(data string) map[string]string {
	return map[string]string{ConfigMapKey: data}
}

func configMapWith(data map[string]string) *corev1.ConfigMap {
	return &corev1.ConfigMap{
		ObjectMeta: metav1.ObjectMeta{Name: ConfigMapName, Namespace: "octoba"},
		Data:       data,
	}
}

func writeConfig(t *testing.T, contents string) string {
	t.Helper()

	path := filepath.Join(t.TempDir(), "webhooks.yaml")
	if err := os.WriteFile(path, []byte(contents), 0o600); err != nil {
		t.Fatalf("write config: %v", err)
	}
	return path
}
