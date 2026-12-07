package work

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/zon/octoba/internal/config"
)

func TestCloneCommandUsesMountedCredentials(t *testing.T) {
	gitDir := t.TempDir()
	privateKey := filepath.Join(gitDir, GitPrivateKeyFile)
	knownHosts := filepath.Join(gitDir, GitKnownHostsFile)
	if err := os.WriteFile(privateKey, []byte("private key contents"), 0o644); err != nil {
		t.Fatalf("write private key: %v", err)
	}
	if err := os.WriteFile(knownHosts, []byte("github.com ssh-ed25519 AAAA"), 0o644); err != nil {
		t.Fatalf("write known hosts: %v", err)
	}
	workspace := t.TempDir()

	command, cleanup, err := cloneCommand(context.Background(), Clone{
		URL:        "git@github.com:zon/octoba",
		Directory:  filepath.Join(workspace, "octoba"),
		PrivateKey: privateKey,
		KnownHosts: knownHosts,
	})
	if err != nil {
		t.Fatalf("cloneCommand() error = %v", err)
	}
	defer cleanup()

	if got := filepath.Base(command.Path); got != "git" {
		t.Errorf("command = %q, want git", command.Path)
	}
	if got := strings.Join(command.Args[1:], " "); got != "clone git@github.com:zon/octoba "+filepath.Join(workspace, "octoba") {
		t.Errorf("arguments = %q", got)
	}
	if got := environmentValue(command.Env, "GIT_TERMINAL_PROMPT"); got != "0" {
		t.Errorf("GIT_TERMINAL_PROMPT = %q, want 0", got)
	}

	sshCommand := environmentValue(command.Env, "GIT_SSH_COMMAND")
	for _, part := range []string{
		"ssh",
		"-i ",
		"IdentitiesOnly=yes",
		"BatchMode=yes",
		"UserKnownHostsFile=" + knownHosts,
		"StrictHostKeyChecking=yes",
	} {
		if !strings.Contains(sshCommand, part) {
			t.Errorf("GIT_SSH_COMMAND = %q, want it to contain %q", sshCommand, part)
		}
	}

	keyPath := sshCommandArgument(t, sshCommand, "-i")
	if !strings.HasPrefix(keyPath, os.TempDir()) {
		t.Errorf("SSH key path = %q, want a private copy", keyPath)
	}
	data, err := os.ReadFile(keyPath)
	if err != nil {
		t.Fatalf("read copied key: %v", err)
	}
	if string(data) != "private key contents" {
		t.Errorf("copied key = %q, want the mounted key contents", data)
	}
	info, err := os.Stat(keyPath)
	if err != nil {
		t.Fatalf("stat copied key: %v", err)
	}
	if got := info.Mode().Perm(); got != 0o600 {
		t.Errorf("copied key permissions = %o, want 600", got)
	}

	cleanup()
	if _, err := os.Stat(keyPath); !os.IsNotExist(err) {
		t.Errorf("copied key still exists after cleanup")
	}
}

func TestCloneCommandUsesSafeKeyDirectly(t *testing.T) {
	privateKey := filepath.Join(t.TempDir(), GitPrivateKeyFile)
	if err := os.WriteFile(privateKey, []byte("key"), 0o600); err != nil {
		t.Fatalf("write private key: %v", err)
	}

	command, cleanup, err := cloneCommand(context.Background(), Clone{
		URL:        "git@github.com:zon/octoba",
		Directory:  filepath.Join(t.TempDir(), "octoba"),
		PrivateKey: privateKey,
	})
	if err != nil {
		t.Fatalf("cloneCommand() error = %v", err)
	}
	defer cleanup()

	sshCommand := environmentValue(command.Env, "GIT_SSH_COMMAND")
	if key := sshCommandArgument(t, sshCommand, "-i"); key != privateKey {
		t.Errorf("SSH key path = %q, want the mounted key %q", key, privateKey)
	}
}

func TestCloneCommandWithoutKnownHostsUsesImageDefaults(t *testing.T) {
	gitDir := t.TempDir()
	privateKey := filepath.Join(gitDir, GitPrivateKeyFile)
	if err := os.WriteFile(privateKey, []byte("key"), 0o600); err != nil {
		t.Fatalf("write private key: %v", err)
	}

	command, cleanup, err := cloneCommand(context.Background(), Clone{
		URL:        "git@github.com:zon/octoba",
		Directory:  filepath.Join(t.TempDir(), "octoba"),
		PrivateKey: privateKey,
	})
	if err != nil {
		t.Fatalf("cloneCommand() error = %v", err)
	}
	defer cleanup()

	sshCommand := environmentValue(command.Env, "GIT_SSH_COMMAND")
	if strings.Contains(sshCommand, "UserKnownHostsFile") {
		t.Errorf("GIT_SSH_COMMAND = %q, want the image known hosts", sshCommand)
	}
	if !strings.Contains(sshCommand, "BatchMode=yes") {
		t.Errorf("GIT_SSH_COMMAND = %q, want no prompting", sshCommand)
	}
}

func TestCloneCommandErrors(t *testing.T) {
	tests := []struct {
		name  string
		clone Clone
		want  string
	}{
		{
			name:  "missing URL",
			clone: Clone{Directory: filepath.Join(t.TempDir(), "repo")},
			want:  "URL is empty",
		},
		{
			name:  "missing directory",
			clone: Clone{URL: "git@github.com:zon/octoba"},
			want:  "directory is empty",
		},
		{
			name: "missing private key",
			clone: Clone{
				URL:        "git@github.com:zon/octoba",
				Directory:  filepath.Join(t.TempDir(), "repo"),
				PrivateKey: filepath.Join(t.TempDir(), "missing"),
			},
			want: "read SSH private key",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			_, _, err := cloneCommand(context.Background(), tt.clone)
			if err == nil || !strings.Contains(err.Error(), tt.want) {
				t.Fatalf("cloneCommand() error = %v, want it to contain %q", err, tt.want)
			}
		})
	}
}

func TestCommandWorkingDirectory(t *testing.T) {
	tests := []struct {
		name      string
		workspace string
		repos     []config.Repo
		want      string
	}{
		{
			name: "default working directory",
			repos: []config.Repo{
				{URI: "github.com/zon/octoba", Dir: "octoba"},
			},
			want: "/workspace",
		},
		{
			name:      "default when workspace is empty",
			workspace: "",
			repos: []config.Repo{
				{URI: "github.com/zon/octoba", Dir: "octoba"},
			},
			want: "/workspace",
		},
		{
			name:      "repository working directory",
			workspace: "/work",
			repos: []config.Repo{
				{URI: "github.com/zon/octoba", Dir: "octoba"},
				{URI: "gitlab.com/group/service.git", Dir: "service", WorkingDir: true},
			},
			want: "/work/service",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := repositoryWorkingDirectory(tt.workspace, tt.repos); got != tt.want {
				t.Errorf("repositoryWorkingDirectory() = %q, want %q", got, tt.want)
			}
		})
	}
}

func sshCommandArgument(t *testing.T, command, name string) string {
	t.Helper()

	fields := strings.Fields(command)
	for index, field := range fields {
		if field == name && index+1 < len(fields) {
			return strings.Trim(fields[index+1], `"'`)
		}
	}
	t.Fatalf("GIT_SSH_COMMAND %q has no %q argument", command, name)
	return ""
}
