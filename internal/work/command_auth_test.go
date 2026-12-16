package work

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/zon/octoba/internal/config"
)

func TestExecuteSetsCommandAuthentication(t *testing.T) {
	tests := []struct {
		name             string
		repos            []config.Repo
		wantToken        string
		wantRepoDir      string
		wantEnv          map[string]string
		wantGitConfigKey string
	}{
		{
			name: "working directory repository",
			repos: []config.Repo{
				{URI: "https://github.com/zon/first", Dir: "first", GitHubInstallationID: "1"},
				{URI: "https://github.com/zon/work", Dir: "work", WorkingDir: true, GitHubInstallationID: "2"},
			},
			wantToken:   "token-work",
			wantRepoDir: "work",
			wantEnv: map[string]string{
				"GH_TOKEN":            "token-work",
				"GITHUB_TOKEN":        "",
				"GH_HOST":             "",
				"GH_ENTERPRISE_TOKEN": "",
				"GH_CONFIG_DIR":       "",
			},
			wantGitConfigKey: "credential.https://github.com.helper",
		},
		{
			name: "first repository",
			repos: []config.Repo{
				{URI: "https://github.com/zon/first", Dir: "first", GitHubInstallationID: "1"},
				{URI: "https://github.com/zon/second", Dir: "second", GitHubInstallationID: "2"},
			},
			wantToken:   "token-first",
			wantRepoDir: "first",
			wantEnv: map[string]string{
				"GH_TOKEN":            "token-first",
				"GITHUB_TOKEN":        "",
				"GH_HOST":             "",
				"GH_ENTERPRISE_TOKEN": "",
				"GH_CONFIG_DIR":       "",
			},
			wantGitConfigKey: "credential.https://github.com.helper",
		},
		{
			name: "github.com host",
			repos: []config.Repo{
				{URI: "https://github.com/zon/octoba", Dir: "octoba", GitHubInstallationID: "1"},
			},
			wantToken:   "token-octoba",
			wantRepoDir: "octoba",
			wantEnv: map[string]string{
				"GH_TOKEN":            "token-octoba",
				"GITHUB_TOKEN":        "",
				"GH_HOST":             "",
				"GH_ENTERPRISE_TOKEN": "",
				"GH_CONFIG_DIR":       "",
			},
			wantGitConfigKey: "credential.https://github.com.helper",
		},
		{
			name: "enterprise host",
			repos: []config.Repo{
				{URI: "https://github.example.com/zon/octoba", Dir: "octoba", GitHubInstallationID: "1"},
			},
			wantToken:   "token-octoba",
			wantRepoDir: "octoba",
			wantEnv: map[string]string{
				"GH_TOKEN":            "",
				"GITHUB_TOKEN":        "",
				"GH_HOST":             "github.example.com",
				"GH_ENTERPRISE_TOKEN": "token-octoba",
				"GH_CONFIG_DIR":       "",
			},
			wantGitConfigKey: "credential.https://github.example.com.helper",
		},
		{
			name: "ssh only",
			repos: []config.Repo{
				{URI: "github.com/zon/octoba", Dir: "octoba"},
			},
			wantEnv: map[string]string{
				"GH_TOKEN":            "",
				"GITHUB_TOKEN":        "",
				"GH_HOST":             "",
				"GH_ENTERPRISE_TOKEN": "",
				"GH_CONFIG_DIR":       "",
			},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			gitDir := t.TempDir()
			if err := os.WriteFile(filepath.Join(gitDir, GitPrivateKeyFile), []byte("key"), 0o600); err != nil {
				t.Fatalf("write private key: %v", err)
			}
			tokens := &commandTokenSource{}
			runner := &commandRunner{}

			executor := &Executor{
				Cloner: &commandCloner{},
				Runner: runner,
				Tokens: tokens,
				Environ: func() []string {
					return []string{
						"GH_TOKEN=stale",
						"GITHUB_TOKEN=stale",
						"GH_HOST=stale",
						"GH_ENTERPRISE_TOKEN=stale",
						"GH_CONFIG_DIR=stale",
						"KEEP=value",
					}
				},
				Executable:   "/usr/local/bin/octoba",
				WorkspaceDir: t.TempDir(),
				GitDir:       gitDir,
				Clock:        fixedWorkClock{now: time.Date(2026, 12, 2, 12, 0, 0, 0, time.UTC)},
			}

			err := executor.Execute(context.Background(), &Plan{
				Config:   Config{Command: []string{"gh", "repo", "view"}, Repos: tt.repos},
				Settings: Settings{PayloadLimit: 1 << 20},
			})
			if err != nil {
				t.Fatalf("Execute() error = %v", err)
			}

			if len(runner.commands) != 1 {
				t.Fatalf("commands = %d, want one", len(runner.commands))
			}
			command := runner.commands[0]
			for name, want := range tt.wantEnv {
				if got := environmentValue(command.Env, name); got != want {
					t.Errorf("%s = %q, want %q", name, got, want)
				}
			}
			if tt.wantGitConfigKey == "" {
				if got := environmentValue(command.Env, "GIT_CONFIG_COUNT"); got != "" {
					t.Errorf("GIT_CONFIG_COUNT = %q, want none", got)
				}
			} else {
				if got := environmentValue(command.Env, "GIT_CONFIG_COUNT"); got != "1" {
					t.Errorf("GIT_CONFIG_COUNT = %q, want 1", got)
				}
				if got := environmentValue(command.Env, "GIT_CONFIG_KEY_0"); got != tt.wantGitConfigKey {
					t.Errorf("GIT_CONFIG_KEY_0 = %q, want %q", got, tt.wantGitConfigKey)
				}
				if got := environmentValue(command.Env, "GIT_CONFIG_VALUE_0"); got != "!gh auth git-credential" {
					t.Errorf("GIT_CONFIG_VALUE_0 = %q", got)
				}
			}
			if got := environmentValue(command.Env, "KEEP"); got != "value" {
				t.Errorf("KEEP = %q, want value", got)
			}
			if strings.Contains(strings.Join(command.Args, " "), "token-") {
				t.Errorf("command args = %v, want no token", command.Args)
			}

			if tt.wantToken == "" {
				if len(tokens.repos) != 0 {
					t.Errorf("token repos = %+v, want none", tokens.repos)
				}
				return
			}
			if len(tokens.repos) == 0 {
				t.Fatal("no token was minted")
			}
			selected := tokens.repos[len(tokens.repos)-1]
			if selected.Dir != tt.wantRepoDir {
				t.Errorf("command token repo = %q, want %q", selected.Dir, tt.wantRepoDir)
			}
		})
	}
}

func TestCommandAuthEnvironmentReplacesInheritedGitConfig(t *testing.T) {
	environment := commandAuthEnvironment([]string{
		"GIT_CONFIG_COUNT=2",
		"GIT_CONFIG_KEY_0=credential.helper",
		"GIT_CONFIG_VALUE_0=store",
		"GIT_CONFIG_KEY_1=user.name",
		"GIT_CONFIG_VALUE_1=Agent",
	}, &commandAuth{token: "token", host: "github.com"})

	if got := environmentValue(environment, "GIT_CONFIG_COUNT"); got != "1" {
		t.Errorf("GIT_CONFIG_COUNT = %q, want 1", got)
	}
	if got := environmentValue(environment, "GIT_CONFIG_KEY_0"); got != "credential.https://github.com.helper" {
		t.Errorf("GIT_CONFIG_KEY_0 = %q", got)
	}
	if got := environmentValue(environment, "GIT_CONFIG_VALUE_0"); got != "!gh auth git-credential" {
		t.Errorf("GIT_CONFIG_VALUE_0 = %q", got)
	}
	if got := environmentValue(environment, "GIT_CONFIG_KEY_1"); got != "" {
		t.Errorf("GIT_CONFIG_KEY_1 = %q, want none", got)
	}
}

type commandTokenSource struct {
	repos []config.Repo
}

func (f *commandTokenSource) Token(_ context.Context, repo config.Repo) (string, error) {
	f.repos = append(f.repos, repo)
	return "token-" + repo.Dir, nil
}

type commandCloner struct {
	clones []Clone
}

func (f *commandCloner) Clone(_ context.Context, clone Clone) error {
	f.clones = append(f.clones, clone)
	return nil
}

type commandRunner struct {
	commands []Command
}

func (f *commandRunner) Run(_ context.Context, command Command) error {
	f.commands = append(f.commands, command)
	return nil
}
