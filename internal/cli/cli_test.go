package cli

import (
	"bytes"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/alecthomas/kong"
	"github.com/zon/octoba/internal/config"
	"github.com/zon/octoba/internal/version"
)

func setCLIKubeconfig(t *testing.T) {
	t.Helper()

	path := filepath.Join(t.TempDir(), "kubeconfig")
	contents := `apiVersion: v1
kind: Config
clusters:
- name: test
  cluster:
    server: http://127.0.0.1:1
contexts:
- name: test
  context:
    cluster: test
    user: test
current-context: test
users:
- name: test
  user: {}
`
	if err := os.WriteFile(path, []byte(contents), 0o600); err != nil {
		t.Fatalf("write kubeconfig: %v", err)
	}
	t.Setenv("KUBECONFIG", path)
}

func TestHelpShowsCommandUsage(t *testing.T) {
	tests := []struct {
		name string
		args []string
	}{
		{name: "long flag", args: []string{"--help"}},
		{name: "short flag", args: []string{"-h"}},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var stdout, stderr bytes.Buffer

			code := Run(tt.args, &stdout, &stderr)

			if code != 0 {
				t.Fatalf("Run() = %d, want 0; stderr: %s", code, stderr.String())
			}
			if !strings.Contains(stdout.String(), "Usage: octoba") {
				t.Errorf("help output does not print command usage:\n%s", stdout.String())
			}
			for _, command := range []string{"apply", "delete", "bootstrap", "validate", "output", "input", "publish", "controller", "work", "gateway"} {
				if !strings.Contains(stdout.String(), command) {
					t.Errorf("help output does not list %q:\n%s", command, stdout.String())
				}
			}
			for _, command := range []string{"dispatcher", "webhooks"} {
				if strings.Contains(stdout.String(), command) {
					t.Errorf("help output lists removed command %q:\n%s", command, stdout.String())
				}
			}
			if stderr.Len() != 0 {
				t.Errorf("help wrote to stderr:\n%s", stderr.String())
			}
		})
	}
}

func TestRemovedCommandsAreRejected(t *testing.T) {
	for _, command := range []string{"dispatcher", "webhooks"} {
		t.Run(command, func(t *testing.T) {
			var stdout, stderr bytes.Buffer

			code := Run([]string{command}, &stdout, &stderr)

			if code == 0 {
				t.Fatalf("Run() = 0, want non-zero; stdout: %s", stdout.String())
			}
			if !strings.Contains(stderr.String(), command) {
				t.Errorf("error does not name %q:\n%s", command, stderr.String())
			}
		})
	}
}

func TestContextFlagIsGlobal(t *testing.T) {
	tests := []struct {
		name string
		args []string
	}{
		{name: "before the command", args: []string{"--context", "kind-test", "apply"}},
		{name: "after the command", args: []string{"apply", "--context", "kind-test"}},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var app App
			parser, err := kong.New(&app, kong.Name("octoba"), kong.Exit(func(int) {}))
			if err != nil {
				t.Fatalf("kong.New() error = %v", err)
			}
			if _, err := parser.Parse(tt.args); err != nil {
				t.Fatalf("Parse(%v) error = %v", tt.args, err)
			}
			if app.Context != "kind-test" {
				t.Errorf("Context = %q, want %q", app.Context, "kind-test")
			}
		})
	}
}

func TestResolveContext(t *testing.T) {
	tests := []struct {
		name        string
		flagContext string
		set         *config.Set
		want        string
	}{
		{
			name:        "flag context",
			flagContext: "kind-flag",
			set:         &config.Set{Context: "kind-config"},
			want:        "kind-flag",
		},
		{
			name: "config context",
			set:  &config.Set{Context: "kind-config"},
			want: "kind-config",
		},
		{
			name: "no context",
			set:  &config.Set{},
			want: "",
		},
		{
			name: "nil set",
			want: "",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := resolveContext(tt.flagContext, tt.set); got != tt.want {
				t.Errorf("resolveContext() = %q, want %q", got, tt.want)
			}
		})
	}
}

func TestVersionShowsBuildVersion(t *testing.T) {
	originalVersion := version.Version
	t.Cleanup(func() { version.Version = originalVersion })
	version.Version = "v1.2.3"

	var stdout, stderr bytes.Buffer
	code := Run([]string{"--version"}, &stdout, &stderr)

	if code != 0 {
		t.Fatalf("Run() = %d, want 0; stderr: %s", code, stderr.String())
	}
	if got := strings.TrimSpace(stdout.String()); got != "v1.2.3" {
		t.Errorf("version output = %q, want %q", got, "v1.2.3")
	}
	if stderr.Len() != 0 {
		t.Errorf("version wrote to stderr:\n%s", stderr.String())
	}
}
