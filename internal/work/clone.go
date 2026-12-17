package work

import (
	"context"
	"errors"
	"fmt"
	"net/url"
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
	Branch     string
	Transport  config.Transport
	PrivateKey string
	KnownHosts string
	Token      string
	Host       string
	GitName    string
	GitEmail   string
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

// TokenSource mints a GitHub App installation token for a repo.
type TokenSource interface {
	Token(ctx context.Context, repo config.Repo) (string, error)
}

// GitCloner clones repositories with the Git command.
type GitCloner struct{}

// Clone clones one repository without prompting.
func (GitCloner) Clone(ctx context.Context, clone Clone) error {
	command, cleanup, err := cloneCommand(ctx, clone)
	if err != nil {
		return err
	}
	defer cleanup()

	output, err := command.CombinedOutput()
	if err != nil {
		message := redactToken(strings.TrimSpace(string(output)), strings.TrimSpace(clone.Token))
		if message == "" {
			return fmt.Errorf("clone %q into %q: %w", clone.URL, clone.Directory, err)
		}
		return fmt.Errorf("clone %q into %q: %w: %s", clone.URL, clone.Directory, err, message)
	}
	return nil
}

func cloneSpecs(ctx context.Context, repos []config.Repo, workspace, gitDir string, tokens TokenSource) ([]Clone, error) {
	clones := make([]Clone, 0, len(repos))
	sshPrepared := false
	privateKey := filepath.Join(gitDir, GitPrivateKeyFile)
	knownHosts := ""

	for _, repo := range repos {
		cloneURL, transport, err := repo.CloneURL()
		if err != nil {
			return nil, fmt.Errorf("clone repository %q: %w", repo.URI, err)
		}
		clone := Clone{
			URL:       cloneURL,
			Directory: filepath.Join(workspace, repo.Dir),
			Branch:    repo.Branch,
			Transport: transport,
		}

		switch transport {
		case config.SSHTransport:
			if !sshPrepared {
				if _, err := os.Stat(privateKey); err != nil {
					return nil, fmt.Errorf("read SSH private key %q: %w", privateKey, err)
				}
				knownHostsPath := filepath.Join(gitDir, GitKnownHostsFile)
				if _, err := os.Stat(knownHostsPath); err == nil {
					knownHosts = knownHostsPath
				} else if !errors.Is(err, os.ErrNotExist) {
					return nil, fmt.Errorf("read SSH known hosts %q: %w", knownHostsPath, err)
				}
				sshPrepared = true
			}
			clone.PrivateKey = privateKey
			clone.KnownHosts = knownHosts
		case config.HTTPSTransport:
			if tokens == nil {
				return nil, fmt.Errorf("clone repository %q: GitHub App credentials are missing", repo.URI)
			}
			token, err := tokens.Token(ctx, repo)
			if err != nil {
				return nil, fmt.Errorf("clone repository %q: %w", repo.URI, err)
			}
			host, _, err := repo.HostPath()
			if err != nil {
				return nil, fmt.Errorf("clone repository %q: %w", repo.URI, err)
			}
			clone.Token = token
			clone.Host = host
		default:
			return nil, fmt.Errorf("clone repository %q: unsupported transport %q", repo.URI, transport)
		}

		clones = append(clones, clone)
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

	if cloneTransport(clone) == config.HTTPSTransport {
		return httpsCloneCommand(ctx, clone)
	}
	return sshCloneCommand(ctx, clone)
}

func cloneTransport(clone Clone) config.Transport {
	if clone.Transport != "" {
		return clone.Transport
	}
	if strings.HasPrefix(clone.URL, "https://") {
		return config.HTTPSTransport
	}
	return config.SSHTransport
}

func sshCloneCommand(ctx context.Context, clone Clone) (*exec.Cmd, func(), error) {
	privateKey, cleanup, err := preparePrivateKey(clone.PrivateKey)
	if err != nil {
		return nil, func() {}, err
	}
	sshCommand := gitSSHCommand(privateKey, clone.KnownHosts)
	command := exec.CommandContext(ctx, "git", cloneArgs(clone)...)
	environment := setEnvironment(os.Environ(), "GIT_TERMINAL_PROMPT", "0")
	environment = setEnvironment(environment, "GIT_SSH_COMMAND", sshCommand)
	command.Env = applyGitIdentity(environment, clone.GitName, clone.GitEmail)
	return command, cleanup, nil
}

func httpsCloneCommand(ctx context.Context, clone Clone) (*exec.Cmd, func(), error) {
	token := strings.TrimSpace(clone.Token)
	if token == "" {
		return nil, func() {}, fmt.Errorf("clone repository %q: installation token is empty", clone.URL)
	}

	host := clone.Host
	if host == "" {
		parsed, err := url.Parse(clone.URL)
		if err != nil || parsed.Host == "" {
			return nil, func() {}, fmt.Errorf("clone repository %q: cannot determine host", clone.URL)
		}
		host = parsed.Host
	}

	configDir, err := os.MkdirTemp("", "octoba-gh-")
	if err != nil {
		return nil, func() {}, fmt.Errorf("create GitHub CLI config directory: %w", err)
	}
	cleanup := func() { _ = os.RemoveAll(configDir) }

	environment := append([]string(nil), os.Environ()...)
	environment = setEnvironment(environment, "GIT_TERMINAL_PROMPT", "0")
	environment = setEnvironment(environment, "GH_TOKEN", token)
	if host != "github.com" {
		environment = setEnvironment(environment, "GH_ENTERPRISE_TOKEN", token)
	}
	environment = setEnvironment(environment, "GH_CONFIG_DIR", configDir)
	environment = configureCredentialHelper(environment, host)
	environment = applyGitIdentity(environment, clone.GitName, clone.GitEmail)

	command := exec.CommandContext(ctx, "git", cloneArgs(clone)...)
	command.Env = environment
	return command, cleanup, nil
}

func applyGitIdentity(environment []string, name, email string) []string {
	if name != "" {
		environment = setEnvironment(environment, "GIT_AUTHOR_NAME", name)
		environment = setEnvironment(environment, "GIT_COMMITTER_NAME", name)
	}
	if email != "" {
		environment = setEnvironment(environment, "GIT_AUTHOR_EMAIL", email)
		environment = setEnvironment(environment, "GIT_COMMITTER_EMAIL", email)
	}
	return environment
}

func cloneArgs(clone Clone) []string {
	args := []string{"clone"}
	if clone.Branch != "" {
		args = append(args, "--branch", clone.Branch)
	}
	return append(args, clone.URL, clone.Directory)
}

func configureCredentialHelper(environment []string, host string) []string {
	environment = removeEnvironment(environment, "GIT_CONFIG_COUNT")
	environment = removeEnvironmentPrefix(environment, "GIT_CONFIG_KEY_")
	environment = removeEnvironmentPrefix(environment, "GIT_CONFIG_VALUE_")
	environment = setEnvironment(environment, "GIT_CONFIG_COUNT", "1")
	environment = setEnvironment(environment, "GIT_CONFIG_KEY_0", "credential.https://"+host+".helper")
	environment = setEnvironment(environment, "GIT_CONFIG_VALUE_0", "!gh auth git-credential")
	return environment
}

func removeEnvironment(environment []string, name string) []string {
	prefix := name + "="
	kept := environment[:0]
	for _, entry := range environment {
		if !strings.HasPrefix(entry, prefix) {
			kept = append(kept, entry)
		}
	}
	return kept
}

func removeEnvironmentPrefix(environment []string, prefix string) []string {
	kept := environment[:0]
	for _, entry := range environment {
		if !strings.HasPrefix(entry, prefix) {
			kept = append(kept, entry)
		}
	}
	return kept
}

func redactToken(text, token string) string {
	if token == "" {
		return text
	}
	return strings.ReplaceAll(text, token, "***")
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
