package config

import (
	"slices"
	"strings"
	"testing"
)

func TestLoadMergesSecretMounts(t *testing.T) {
	root := t.TempDir()
	writeFile(t, root, ".octoba/config.yaml", `namespace: shop
secrets:
  - name: shared
    destDir: /run/shared
  - name: orders-token
    destDir: /run/orders
triggers:
  orders.created:
    command: [run]
    secrets:
      - name: orders-token
        destFile: /run/secrets/token
      - name: extra
        destDir: secrets/extra
  orders.shipped:
    command: [ship]
`)

	set, err := Load(root)
	if err != nil {
		t.Fatalf("Load() error = %v", err)
	}

	config := set.Configs[0]
	top := []Secret{
		{Name: "shared", DestDir: "/run/shared"},
		{Name: "orders-token", DestDir: "/run/orders"},
	}
	if !slices.Equal(config.Secrets, top) {
		t.Errorf("top-level secrets = %+v, want %+v", config.Secrets, top)
	}

	tests := []struct {
		pattern string
		want    []Secret
	}{
		{
			pattern: "orders.created",
			want: []Secret{
				{Name: "shared", DestDir: "/run/shared"},
				{Name: "orders-token", DestFile: "/run/secrets/token"},
				{Name: "extra", DestDir: "/workspace/secrets/extra"},
			},
		},
		{
			pattern: "orders.shipped",
			want:    top,
		},
	}

	for _, tt := range tests {
		t.Run(tt.pattern, func(t *testing.T) {
			got := config.Triggers[tt.pattern].Secrets
			if !slices.Equal(got, tt.want) {
				t.Errorf("workflow secrets = %+v, want %+v", got, tt.want)
			}
		})
	}
}

func TestLoadResolvesSecretDestinations(t *testing.T) {
	tests := []struct {
		name    string
		mount   string
		want    Secret
		wantKey string
	}{
		{
			name:  "default",
			mount: "name: orders-token",
			want:  Secret{Name: "orders-token", DestDir: "/etc/octoba/secrets/orders-token"},
		},
		{
			name:    "single key",
			mount:   "name: orders-token\n    destFile: /run/secrets/token",
			want:    Secret{Name: "orders-token", DestFile: "/run/secrets/token"},
			wantKey: "token",
		},
		{
			name:  "absolute directory",
			mount: "name: orders-token\n    destDir: /run/secrets/orders",
			want:  Secret{Name: "orders-token", DestDir: "/run/secrets/orders"},
		},
		{
			name:  "relative file",
			mount: "name: orders-token\n    destFile: run/secrets/token",
			want:  Secret{Name: "orders-token", DestFile: "/workspace/run/secrets/token"},
		},
		{
			name:  "relative directory",
			mount: "name: orders-token\n    destDir: secrets",
			want:  Secret{Name: "orders-token", DestDir: "/workspace/secrets"},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			root := t.TempDir()
			writeFile(t, root, ".octoba/config.yaml", `namespace: shop
secrets:
  - `+tt.mount+`
triggers:
  orders.created:
    command: [run]
`)

			set, err := Load(root)
			if err != nil {
				t.Fatalf("Load() error = %v", err)
			}

			if got := set.Configs[0].Secrets[0]; got != tt.want {
				t.Errorf("secret = %+v, want %+v", got, tt.want)
			}
			if got := set.Configs[0].Triggers["orders.created"].Secrets[0]; got != tt.want {
				t.Errorf("workflow secret = %+v, want %+v", got, tt.want)
			}
			if tt.wantKey != "" {
				if got := set.Configs[0].Secrets[0].FileKey(); got != tt.wantKey {
					t.Errorf("Secret.FileKey() = %q, want %q", got, tt.wantKey)
				}
			}
		})
	}
}

func TestLoadRejectsInvalidSecretMounts(t *testing.T) {
	builtin := []string{
		"/etc/octoba/work.yaml",
		"/etc/octoba/nats",
		"/etc/octoba/git",
		"/inputs",
		"/outputs",
		"/workspace",
	}

	tests := []struct {
		name      string
		config    string
		wantField string
		contains  []string
	}{
		{
			name: "top-level missing name",
			config: `secrets:
  - destDir: /run/secrets
`,
			wantField: "secrets[0]",
			contains:  []string{"name"},
		},
		{
			name: "workflow missing name",
			config: `triggers:
  orders.created:
    command: [run]
    secrets:
      - destFile: /run/secrets/token
`,
			wantField: "triggers.orders.created.secrets[0]",
			contains:  []string{"name"},
		},
		{
			name: "top-level repeated name",
			config: `secrets:
  - name: orders-token
    destDir: /run/one
  - name: orders-token
    destDir: /run/two
`,
			wantField: "secrets[1]",
			contains:  []string{"orders-token", "already"},
		},
		{
			name: "workflow repeated name",
			config: `triggers:
  orders.created:
    command: [run]
    secrets:
      - name: orders-token
        destDir: /run/one
      - name: orders-token
        destDir: /run/two
`,
			wantField: "triggers.orders.created.secrets[1]",
			contains:  []string{"orders-token", "already"},
		},
		{
			name: "top-level both destinations",
			config: `secrets:
  - name: orders-token
    destFile: /run/secrets/token
    destDir: /run/secrets
`,
			wantField: "secrets[0]",
			contains:  []string{"destFile", "destDir"},
		},
		{
			name: "secret name is dot",
			config: `secrets:
  - name: "."
`,
			wantField: "secrets[0]",
			contains:  []string{"destination"},
		},
		{
			name: "secret name is dot dot",
			config: `secrets:
  - name: ".."
`,
			wantField: "secrets[0]",
			contains:  []string{"destination"},
		},
		{
			name: "secret name escapes default directory",
			config: `secrets:
  - name: ../../etc/octoba
`,
			wantField: "secrets[0]",
			contains:  []string{"../../etc/octoba", "destination"},
		},
		{
			name: "workflow both destinations",
			config: `triggers:
  orders.created:
    command: [run]
    secrets:
      - name: orders-token
        destFile: /run/secrets/token
        destDir: /run/secrets
`,
			wantField: "triggers.orders.created.secrets[0]",
			contains:  []string{"destFile", "destDir"},
		},
		{
			name: "top-level duplicate destination",
			config: `secrets:
  - name: one
    destDir: /run/secrets
  - name: two
    destDir: /run/secrets
`,
			wantField: "secrets[1]",
			contains:  []string{"/run/secrets", "already"},
		},
		{
			name: "workflow duplicate destination",
			config: `triggers:
  orders.created:
    command: [run]
    secrets:
      - name: one
        destDir: /run/secrets
      - name: two
        destDir: /run/secrets
`,
			wantField: "triggers.orders.created.secrets[1]",
			contains:  []string{"/run/secrets", "already"},
		},
		{
			name: "top-level overlapping destination",
			config: `secrets:
  - name: one
    destDir: /run/secrets
  - name: two
    destFile: /run/secrets/token
`,
			wantField: "secrets[1]",
			contains:  []string{"/run/secrets", "/run/secrets/token", "overlaps"},
		},
		{
			name: "workflow overlapping destination",
			config: `triggers:
  orders.created:
    command: [run]
    secrets:
      - name: one
        destFile: /run/secrets/token
      - name: two
        destDir: /run/secrets
`,
			wantField: "triggers.orders.created.secrets[1]",
			contains:  []string{"/run/secrets", "/run/secrets/token", "overlaps"},
		},
		{
			name: "duplicate destination across lists",
			config: `secrets:
  - name: one
    destDir: /run/secrets
triggers:
  orders.created:
    command: [run]
    secrets:
      - name: two
        destDir: /run/secrets
`,
			wantField: "triggers.orders.created.secrets[0]",
			contains:  []string{"/run/secrets", "already"},
		},
		{
			name: "overlapping destination across lists",
			config: `secrets:
  - name: one
    destDir: /run/secrets
triggers:
  orders.created:
    command: [run]
    secrets:
      - name: two
        destFile: /run/secrets/token
`,
			wantField: "triggers.orders.created.secrets[0]",
			contains:  []string{"/run/secrets", "/run/secrets/token", "overlaps"},
		},
		{
			name: "overlapping destination across lists reverse",
			config: `secrets:
  - name: one
    destFile: /run/secrets/token
triggers:
  orders.created:
    command: [run]
    secrets:
      - name: two
        destDir: /run/secrets
`,
			wantField: "triggers.orders.created.secrets[0]",
			contains:  []string{"/run/secrets", "/run/secrets/token", "overlaps"},
		},
		{
			name: "repo destination",
			config: `repos:
  - uri: github.com/zon/octoba
    dir: service
secrets:
  - name: shared
    destDir: /workspace/service
triggers:
  orders.created:
    command: [run]
`,
			wantField: "secrets[0]",
			contains:  []string{"/workspace/service"},
		},
		{
			name: "destination inside repo",
			config: `repos:
  - uri: github.com/zon/octoba
    dir: service
secrets:
  - name: shared
    destDir: /workspace/service/secrets
triggers:
  orders.created:
    command: [run]
`,
			wantField: "secrets[0]",
			contains:  []string{"/workspace/service/secrets"},
		},
		{
			name: "relative destination inside repo",
			config: `repos:
  - uri: github.com/zon/octoba
    dir: service
secrets:
  - name: shared
    destDir: service/secrets
triggers:
  orders.created:
    command: [run]
`,
			wantField: "secrets[0]",
			contains:  []string{"service/secrets"},
		},
		{
			name: "relative destination escapes workspace",
			config: `secrets:
  - name: shared
    destDir: ../outside
`,
			wantField: "secrets[0]",
			contains:  []string{"outside", "/workspace"},
		},
		{
			name: "mapping in name",
			config: `secrets:
  - name: "{{subject}}"
`,
			wantField: "secrets[0]",
			contains:  []string{"mapping"},
		},
		{
			name: "mapping in file destination",
			config: `secrets:
  - name: shared
    destFile: "/run/{{subject}}/token"
`,
			wantField: "secrets[0]",
			contains:  []string{"mapping"},
		},
		{
			name: "mapping in workflow directory destination",
			config: `triggers:
  orders.created:
    command: [run]
    secrets:
      - name: shared
        destDir: "{{body.path}}"
`,
			wantField: "triggers.orders.created.secrets[0]",
			contains:  []string{"mapping"},
		},
		{
			name: "destination shadows built-in mounts",
			config: `secrets:
  - name: shared
    destDir: /etc/octoba
`,
			wantField: "secrets[0]",
			contains:  []string{"/etc/octoba", "reserved"},
		},
		{
			name: "destination shadows default secret directory",
			config: `secrets:
  - name: shared
    destDir: /etc/octoba/secrets
`,
			wantField: "secrets[0]",
			contains:  []string{"/etc/octoba/secrets", "reserved"},
		},
		{
			name: "destination shadows /etc",
			config: `secrets:
  - name: shared
    destDir: /etc
`,
			wantField: "secrets[0]",
			contains:  []string{"/etc", "reserved"},
		},
		{
			name: "root destination",
			config: `secrets:
  - name: shared
    destDir: /
`,
			wantField: "secrets[0]",
			contains:  []string{`"/"`, "reserved"},
		},
	}

	for _, destination := range builtin {
		tests = append(tests, struct {
			name      string
			config    string
			wantField string
			contains  []string
		}{
			name: "built-in destination " + destination,
			config: `secrets:
  - name: shared
    destDir: ` + destination + `
`,
			wantField: "secrets[0]",
			contains:  []string{destination},
		})
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			root := t.TempDir()
			writeFile(t, root, ".octoba/config.yaml", "namespace: shop\n"+tt.config)

			_, err := Load(root)
			configErr := requireConfigError(t, err)
			if configErr.File != ".octoba/config.yaml" {
				t.Errorf("error file = %q, want %q", configErr.File, ".octoba/config.yaml")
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
