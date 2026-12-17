package config

import (
	"strings"
	"testing"
)

func TestLoadResolvesGitIdentity(t *testing.T) {
	tests := []struct {
		name      string
		config    string
		wantName  string
		wantEmail string
	}{
		{
			name: "defaults",
			config: `triggers:
  orders.created:
    command: [run]
`,
			wantName:  DefaultGitUserName,
			wantEmail: DefaultGitUserEmail,
		},
		{
			name: "empty git object uses defaults",
			config: `git: {}
triggers:
  orders.created:
    command: [run]
`,
			wantName:  DefaultGitUserName,
			wantEmail: DefaultGitUserEmail,
		},
		{
			name: "explicit identity",
			config: `git:
  user:
    name: octocat
    email: octocat@example.com
triggers:
  orders.created:
    command: [run]
`,
			wantName:  "octocat",
			wantEmail: "octocat@example.com",
		},
		{
			name: "name override keeps default email",
			config: `git:
  user:
    name: octocat
triggers:
  orders.created:
    command: [run]
`,
			wantName:  "octocat",
			wantEmail: DefaultGitUserEmail,
		},
		{
			name: "email override keeps default name",
			config: `git:
  user:
    email: octocat@example.com
triggers:
  orders.created:
    command: [run]
`,
			wantName:  DefaultGitUserName,
			wantEmail: "octocat@example.com",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			root := t.TempDir()
			writeFile(t, root, ".octoba/config.yaml", "namespace: shop\n"+tt.config)

			set, err := Load(root)
			if err != nil {
				t.Fatalf("Load() error = %v", err)
			}

			user := set.Configs[0].Git.User
			if user.Name != tt.wantName {
				t.Errorf("git.user.name = %q, want %q", user.Name, tt.wantName)
			}
			if user.Email != tt.wantEmail {
				t.Errorf("git.user.email = %q, want %q", user.Email, tt.wantEmail)
			}
		})
	}
}

func TestLoadRejectsInvalidGitIdentity(t *testing.T) {
	tests := []struct {
		name      string
		config    string
		wantField string
	}{
		{
			name: "empty name",
			config: `git:
  user:
    name: ""
triggers:
  orders.created:
    command: [run]
`,
			wantField: "git.user.name",
		},
		{
			name: "whitespace name",
			config: `git:
  user:
    name: "   "
triggers:
  orders.created:
    command: [run]
`,
			wantField: "git.user.name",
		},
		{
			name: "null name",
			config: `git:
  user:
    name:
triggers:
  orders.created:
    command: [run]
`,
			wantField: "git.user.name",
		},
		{
			name: "empty email",
			config: `git:
  user:
    email: ""
triggers:
  orders.created:
    command: [run]
`,
			wantField: "git.user.email",
		},
		{
			name: "whitespace email",
			config: `git:
  user:
    email: " 	 "
triggers:
  orders.created:
    command: [run]
`,
			wantField: "git.user.email",
		},
		{
			name: "mapping in name",
			config: `git:
  user:
    name: "{{body.name}}"
triggers:
  orders.created:
    command: [run]
`,
			wantField: "git.user.name",
		},
		{
			name: "mapping in email",
			config: `git:
  user:
    email: "{{subject}}@example.com"
triggers:
  orders.created:
    command: [run]
`,
			wantField: "git.user.email",
		},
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
			if strings.Contains(tt.name, "mapping") && !strings.Contains(err.Error(), "mapping") {
				t.Errorf("error %q does not mention a mapping", err)
			}
		})
	}
}
