package work

import (
	"context"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"

	"github.com/zon/octoba/internal/config"
)

const (
	// GitDir is where the work step reads its SSH credentials.
	GitDir = "/etc/octoba/git"
	// WorkspaceDir is where the work step clones repositories.
	WorkspaceDir = "/workspace"
	// GitPrivateKeyFile is the SSH private key file in GitDir.
	GitPrivateKeyFile = "ssh-privatekey"
	// GitKnownHostsFile is the optional SSH known hosts file in GitDir.
	GitKnownHostsFile = "ssh-knownhosts"
)

// Clone is one repository clone a work step performs.
type Clone struct {
	URL        string
	Directory  string
	PrivateKey string
	KnownHosts string
}

// Cloner clones one repository into its work directory.
type Cloner interface {
	Clone(ctx context.Context, clone Clone) error
}

// ClonerFunc adapts a function to a Cloner.
type ClonerFunc func(context.Context, Clone) error

// Clone calls the function.
func (f ClonerFunc) Clone(ctx context.Context, clone Clone) error {
	return f(ctx, clone)
}

// GitCloner clones repositories with the Git command.
type GitCloner struct{}

// Clone clones one repository over SSH without prompting.
func (GitCloner) Clone(ctx context.Context, clone Clone) error {
	command, cleanup, err := cloneCommand(ctx, clone)
	if err != nil {
		return err
	}
	defer cleanup()

	output, err := command.CombinedOutput()
	if err != nil {
		message := strings.TrimSpace(string(output))
		if message == "" {
			return fmt.Errorf("clone %q into %q: %w", clone.URL, clone.Directory, err)
		}
		return fmt.Errorf("clone %q into %q: %w: %s", clone.URL, clone.Directory, err, message)
	}
	return nil
}

func cloneSpecs(repos []config.Repo, workspace, gitDir string) ([]Clone, error) {
	clones := make([]Clone, 0, len(repos))
	privateKey := filepath.Join(gitDir, GitPrivateKeyFile)
	knownHosts := ""
	if _, err := os.Stat(filepath.Join(gitDir, GitKnownHostsFile)); err == nil {
		knownHosts = filepath.Join(gitDir, GitKnownHostsFile)
	}

	for _, repo := range repos {
		url, err := repo.SSHURL()
		if err != nil {
			return nil, fmt.Errorf("clone repository %q: %w", repo.URI, err)
		}
		clones = append(clones, Clone{
			URL:        url,
			Directory:  filepath.Join(workspace, repo.Dir),
			PrivateKey: privateKey,
			KnownHosts: knownHosts,
		})
	}
	return clones, nil
}

func cloneCommand(ctx context.Context, clone Clone) (*exec.Cmd, func(), error) {
	if strings.TrimSpace(clone.URL) == "" {
		return nil, func() {}, fmt.Errorf("clone repository: URL is empty")
	}
	if strings.TrimSpace(clone.Directory) == "" {
		return nil, func() {}, fmt.Errorf("clone repository %q: directory is empty", clone.URL)
	}
	if err := os.MkdirAll(filepath.Dir(clone.Directory), 0o755); err != nil {
		return nil, func() {}, fmt.Errorf("clone repository %q: create workspace: %w", clone.URL, err)
	}

	privateKey, cleanup, err := preparePrivateKey(clone.PrivateKey)
	if err != nil {
		return nil, func() {}, err
	}
	sshCommand := gitSSHCommand(privateKey, clone.KnownHosts)
	command := exec.CommandContext(ctx, "git", "clone", clone.URL, clone.Directory)
	command.Env = setEnvironment(os.Environ(), "GIT_TERMINAL_PROMPT", "0")
	command.Env = setEnvironment(command.Env, "GIT_SSH_COMMAND", sshCommand)
	return command, cleanup, nil
}

func preparePrivateKey(path string) (string, func(), error) {
	if path == "" {
		return "", func() {}, nil
	}

	info, err := os.Stat(path)
	if err != nil {
		return "", func() {}, fmt.Errorf("read SSH private key %q: %w", path, err)
	}
	if info.Mode().Perm()&0o077 == 0 {
		return path, func() {}, nil
	}

	data, err := os.ReadFile(path)
	if err != nil {
		return "", func() {}, fmt.Errorf("read SSH private key %q: %w", path, err)
	}
	dir, err := os.MkdirTemp("", "octoba-git-")
	if err != nil {
		return "", func() {}, fmt.Errorf("create SSH key directory: %w", err)
	}
	cleanup := func() { _ = os.RemoveAll(dir) }
	target := filepath.Join(dir, GitPrivateKeyFile)
	if err := os.WriteFile(target, data, 0o600); err != nil {
		cleanup()
		return "", func() {}, fmt.Errorf("write SSH private key copy: %w", err)
	}
	return target, cleanup, nil
}

func gitSSHCommand(privateKey, knownHosts string) string {
	parts := []string{"ssh"}
	if privateKey != "" {
		parts = append(parts, "-i", shellQuote(privateKey))
	}
	parts = append(parts, "-o", "IdentitiesOnly=yes", "-o", "BatchMode=yes")
	if knownHosts != "" {
		parts = append(parts,
			"-o", "UserKnownHostsFile="+shellQuote(knownHosts),
			"-o", "GlobalKnownHostsFile=/dev/null",
			"-o", "StrictHostKeyChecking=yes",
		)
	}
	return strings.Join(parts, " ")
}

func shellQuote(value string) string {
	if value != "" && !strings.ContainsAny(value, " \t\n'\"\\$`!*?[]{}()<>|&;#") {
		return value
	}
	return "'" + strings.ReplaceAll(value, "'", `'\''`) + "'"
}

func repositoryWorkingDirectory(workspace string, repos []config.Repo) string {
	if workspace == "" {
		workspace = WorkspaceDir
	}
	for _, repo := range repos {
		if repo.WorkingDir {
			return filepath.Join(workspace, repo.Dir)
		}
	}
	return workspace
}
