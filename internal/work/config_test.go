package work

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestLoadConfig(t *testing.T) {
	path := writeConfig(t, `
command: [run, "{{body.order}}"]
args: ["{{header.tenant}}"]
repos:
  - uri: github.com/zon/octoba
    dir: octoba
  - uri: gitlab.com/group/service.git
    dir: service
    branch: dev
    workingDir: true
attempts: 3
deadLetter:
  subject: orders.failed
  attempts: 3
out:
  - subject: review.created
    default: "{{subject}}"
`)

	work, err := LoadConfig(path)
	if err != nil {
		t.Fatalf("LoadConfig() error = %v", err)
	}

	if strings.Join(work.Command, ",") != `run,{{body.order}}` {
		t.Errorf("Command = %v", work.Command)
	}
	if strings.Join(work.Args, ",") != "{{header.tenant}}" {
		t.Errorf("Args = %v", work.Args)
	}
	if len(work.Repos) != 2 {
		t.Fatalf("Repos = %+v, want 2", work.Repos)
	}
	if work.Repos[0].URI != "github.com/zon/octoba" || work.Repos[0].Dir != "octoba" || work.Repos[0].WorkingDir {
		t.Errorf("Repos[0] = %+v", work.Repos[0])
	}
	if work.Repos[1].URI != "gitlab.com/group/service.git" || work.Repos[1].Dir != "service" || work.Repos[1].Branch != "dev" || !work.Repos[1].WorkingDir {
		t.Errorf("Repos[1] = %+v", work.Repos[1])
	}
	if work.Attempts != 3 {
		t.Errorf("Attempts = %d, want 3", work.Attempts)
	}
	if work.DeadLetter == nil || work.DeadLetter.Subject != "orders.failed" {
		t.Errorf("DeadLetter = %+v", work.DeadLetter)
	}
	if len(work.Out) != 1 || work.Out[0].Subject != "review.created" {
		t.Fatalf("Out = %+v", work.Out)
	}
	if work.Out[0].Default != "{{subject}}" {
		t.Errorf("Out[0].Default = %q", work.Out[0].Default)
	}
}

func TestLoadConfigReadsGitIdentity(t *testing.T) {
	work, err := LoadConfig(writeConfig(t, `
command: [run]
attempts: 1
git:
  user:
    name: octocat
    email: octocat@example.com
`))
	if err != nil {
		t.Fatalf("LoadConfig() error = %v", err)
	}
	if work.Git.User.Name != "octocat" || work.Git.User.Email != "octocat@example.com" {
		t.Errorf("Git = %+v, want octocat identity", work.Git)
	}
}

func TestLoadConfigReadsCron(t *testing.T) {
	work, err := LoadConfig(writeConfig(t, `
cron: "0 9 * * 1-5"
command: [run]
attempts: 1
`))
	if err != nil {
		t.Fatalf("LoadConfig() error = %v", err)
	}
	if work.Cron != "0 9 * * 1-5" {
		t.Errorf("Cron = %q, want 0 9 * * 1-5", work.Cron)
	}
}

func TestLoadConfigReadsSchemasAndInput(t *testing.T) {
	work, err := LoadConfig(writeConfig(t, `
input:
  schema: order
schemas:
  order:
    type: object
    properties:
      id: {type: string}
command: [run]
attempts: 1
`))
	if err != nil {
		t.Fatalf("LoadConfig() error = %v", err)
	}
	if work.Input == nil || work.Input.Schema != "order" {
		t.Errorf("Input = %+v, want the order schema reference", work.Input)
	}
	document, ok := work.Schemas["order"]
	if !ok {
		t.Fatalf("Schemas = %#v, want the order document", work.Schemas)
	}
	if document["type"] != "object" {
		t.Errorf("order schema type = %v, want object", document["type"])
	}
}

func TestLoadConfigErrors(t *testing.T) {
	tests := []struct {
		name    string
		path    string
		content string
		want    string
	}{
		{
			name: "missing file",
			path: filepath.Join(t.TempDir(), "missing.yaml"),
			want: "read work ConfigMap",
		},
		{
			name:    "invalid YAML",
			content: "[",
			want:    "parse work ConfigMap",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			path := tt.path
			if path == "" {
				path = writeConfig(t, tt.content)
			}

			_, err := LoadConfig(path)
			if err == nil || !strings.Contains(err.Error(), tt.want) {
				t.Fatalf("LoadConfig() error = %v, want it to contain %q", err, tt.want)
			}
		})
	}
}

func writeConfig(t *testing.T, content string) string {
	t.Helper()

	path := filepath.Join(t.TempDir(), "work.yaml")
	if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
		t.Fatalf("write work config: %v", err)
	}
	return path
}

func TestLoadConfigResolvesGitIdentityDefaultsAndOverrides(t *testing.T) {
	tests := []struct {
		name      string
		git       string
		wantName  string
		wantEmail string
	}{
		{
			name:      "defaults",
			git:       "",
			wantName:  "ralph-zon[bot]",
			wantEmail: "ralph-zon[bot]@users.noreply.github.com",
		},
		{
			name: "partial name",
			git: `git:
  user:
    name: octocat
`,
			wantName:  "octocat",
			wantEmail: "ralph-zon[bot]@users.noreply.github.com",
		},
		{
			name: "partial email",
			git: `git:
  user:
    email: octocat@example.com
`,
			wantName:  "ralph-zon[bot]",
			wantEmail: "octocat@example.com",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			work, err := LoadConfig(writeConfig(t, "command: [run]\nattempts: 1\n"+tt.git))
			if err != nil {
				t.Fatalf("LoadConfig() error = %v", err)
			}
			if work.Git == nil {
				t.Fatal("Git = nil, want a resolved identity")
			}
			if work.Git.User.Name != tt.wantName || work.Git.User.Email != tt.wantEmail {
				t.Errorf("Git = %+v, want %q <%q>", work.Git.User, tt.wantName, tt.wantEmail)
			}
		})
	}
}

func TestLoadConfigRejectsEmptyGitIdentity(t *testing.T) {
	for _, field := range []string{"name", "email"} {
		t.Run(field, func(t *testing.T) {
			_, err := LoadConfig(writeConfig(t, "command: [run]\nattempts: 1\ngit:\n  user:\n    "+field+": \" \"\n"))
			if err == nil || !strings.Contains(err.Error(), "git.user."+field) {
				t.Fatalf("LoadConfig() error = %v, want git.user.%s", err, field)
			}
		})
	}
}
