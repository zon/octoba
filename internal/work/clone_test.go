package work

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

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

func TestCloneCommandChecksOutBranch(t *testing.T) {
	workspace := t.TempDir()
	privateKey := filepath.Join(t.TempDir(), GitPrivateKeyFile)
	if err := os.WriteFile(privateKey, []byte("key"), 0o600); err != nil {
		t.Fatalf("write private key: %v", err)
	}

	command, cleanup, err := cloneCommand(context.Background(), Clone{
		URL:        "git@github.com:zon/octoba",
		Directory:  filepath.Join(workspace, "octoba"),
		Branch:     "dev",
		PrivateKey: privateKey,
	})
	if err != nil {
		t.Fatalf("cloneCommand() error = %v", err)
	}
	defer cleanup()

	want := "clone --branch dev git@github.com:zon/octoba " + filepath.Join(workspace, "octoba")
	if got := strings.Join(command.Args[1:], " "); got != want {
		t.Errorf("arguments = %q, want %q", got, want)
	}
}

func TestCloneCommandHTTPSChecksOutBranch(t *testing.T) {
	workspace := t.TempDir()
	command, cleanup, err := cloneCommand(context.Background(), Clone{
		URL:       "https://github.com/zon/octoba",
		Directory: filepath.Join(workspace, "octoba"),
		Branch:    "feature/test",
		Host:      "github.com",
		Token:     "token",
	})
	if err != nil {
		t.Fatalf("cloneCommand() error = %v", err)
	}
	defer cleanup()

	want := "clone --branch feature/test https://github.com/zon/octoba " + filepath.Join(workspace, "octoba")
	if got := strings.Join(command.Args[1:], " "); got != want {
		t.Errorf("arguments = %q, want %q", got, want)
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

func TestCloneCommandHTTPSUsesInstallationToken(t *testing.T) {
	const token = "installation-token-secret"
	workspace := t.TempDir()

	command, cleanup, err := cloneCommand(context.Background(), Clone{
		URL:       "https://github.com/zon/octoba",
		Directory: filepath.Join(workspace, "octoba"),
		Host:      "github.com",
		Token:     token,
	})
	if err != nil {
		t.Fatalf("cloneCommand() error = %v", err)
	}
	defer cleanup()

	if got := strings.Join(command.Args[1:], " "); got != "clone https://github.com/zon/octoba "+filepath.Join(workspace, "octoba") {
		t.Errorf("arguments = %q", got)
	}
	if strings.Contains(strings.Join(command.Args, " "), token) {
		t.Errorf("clone arguments hold the token: %q", command.Args)
	}
	if got := environmentValue(command.Env, "GIT_TERMINAL_PROMPT"); got != "0" {
		t.Errorf("GIT_TERMINAL_PROMPT = %q, want 0", got)
	}
	if got := environmentValue(command.Env, "GH_TOKEN"); got != token {
		t.Errorf("GH_TOKEN = %q, want the installation token", got)
	}
	if got := environmentValue(command.Env, "GIT_SSH_COMMAND"); got != "" {
		t.Errorf("GIT_SSH_COMMAND = %q, want no SSH command", got)
	}

	configDir := environmentValue(command.Env, "GH_CONFIG_DIR")
	if configDir == "" {
		t.Fatal("GH_CONFIG_DIR is empty, want a temporary directory")
	}
	if info, err := os.Stat(configDir); err != nil || !info.IsDir() {
		t.Fatalf("GH_CONFIG_DIR %q is not a directory: %v", configDir, err)
	}

	if got := environmentValue(command.Env, "GIT_CONFIG_COUNT"); got != "1" {
		t.Errorf("GIT_CONFIG_COUNT = %q, want 1", got)
	}
	if got := environmentValue(command.Env, "GIT_CONFIG_KEY_0"); got != "credential.https://github.com.helper" {
		t.Errorf("GIT_CONFIG_KEY_0 = %q", got)
	}
	if got := environmentValue(command.Env, "GIT_CONFIG_VALUE_0"); got != "!gh auth git-credential" {
		t.Errorf("GIT_CONFIG_VALUE_0 = %q", got)
	}
	if got := environmentValue(command.Env, "GH_ENTERPRISE_TOKEN"); got != "" {
		t.Errorf("GH_ENTERPRISE_TOKEN = %q, want none for github.com", got)
	}

	cleanup()
	if _, err := os.Stat(configDir); !os.IsNotExist(err) {
		t.Errorf("temporary GitHub CLI config still exists after cleanup")
	}
}

func TestCloneCommandHTTPSUsesEnterpriseToken(t *testing.T) {
	const token = "enterprise-token"
	command, cleanup, err := cloneCommand(context.Background(), Clone{
		URL:       "https://github.example.com/zon/octoba",
		Directory: filepath.Join(t.TempDir(), "octoba"),
		Transport: config.HTTPSTransport,
		Token:     token,
	})
	if err != nil {
		t.Fatalf("cloneCommand() error = %v", err)
	}
	defer cleanup()

	if got := environmentValue(command.Env, "GH_TOKEN"); got != token {
		t.Errorf("GH_TOKEN = %q, want the installation token", got)
	}
	if got := environmentValue(command.Env, "GH_ENTERPRISE_TOKEN"); got != token {
		t.Errorf("GH_ENTERPRISE_TOKEN = %q, want the installation token", got)
	}
	if got := environmentValue(command.Env, "GIT_CONFIG_KEY_0"); got != "credential.https://github.example.com.helper" {
		t.Errorf("GIT_CONFIG_KEY_0 = %q", got)
	}
}

func TestCloneCommandRejectsEmptyHTTPSInstallationToken(t *testing.T) {
	_, _, err := cloneCommand(context.Background(), Clone{
		URL:       "https://github.com/zon/octoba",
		Directory: filepath.Join(t.TempDir(), "octoba"),
		Transport: config.HTTPSTransport,
	})
	if err == nil || !strings.Contains(err.Error(), "installation token is empty") {
		t.Fatalf("cloneCommand() error = %v, want an empty installation token error", err)
	}
}

func TestCloneSpecsPinnedInstallation(t *testing.T) {
	now := time.Date(2026, 12, 2, 12, 0, 0, 0, time.UTC)
	key := testGitHubAppKey(t)
	credentials := testGitHubAppCredentials(t, "123456", key)

	var lookupCalls, tokenCalls atomic.Int64
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.Method == http.MethodPost && r.URL.Path == "/app/installations/7890/access_tokens":
			tokenCalls.Add(1)
			_, _ = fmt.Fprint(w, `{"token":"pinned-token","expires_at":"2026-12-02T13:00:00Z"}`)
		case r.Method == http.MethodGet:
			lookupCalls.Add(1)
			w.WriteHeader(http.StatusNotFound)
		default:
			t.Errorf("unexpected request %s %s", r.Method, r.URL.Path)
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer server.Close()

	app := &GitHubApp{
		Credentials: credentials,
		Client:      server.Client(),
		BaseURL:     server.URL,
		Clock:       fixedWorkClock{now: now},
	}
	clones, err := cloneSpecs(context.Background(), []config.Repo{{
		URI:                  "https://github.com/zon/octoba",
		Dir:                  "octoba",
		Branch:               "dev",
		GitHubInstallationID: "7890",
	}}, "/workspace", t.TempDir(), app)
	if err != nil {
		t.Fatalf("cloneSpecs() error = %v", err)
	}

	if len(clones) != 1 {
		t.Fatalf("clones = %+v, want one repository", clones)
	}
	clone := clones[0]
	if clone.URL != "https://github.com/zon/octoba" {
		t.Errorf("URL = %q, want the HTTPS URI", clone.URL)
	}
	if clone.Transport != config.HTTPSTransport {
		t.Errorf("transport = %q, want HTTPS", clone.Transport)
	}
	if clone.Directory != "/workspace/octoba" {
		t.Errorf("directory = %q, want /workspace/octoba", clone.Directory)
	}
	if clone.Branch != "dev" {
		t.Errorf("branch = %q, want dev", clone.Branch)
	}
	if clone.Token != "pinned-token" {
		t.Errorf("token = %q, want pinned-token", clone.Token)
	}
	if clone.Host != "github.com" {
		t.Errorf("host = %q, want github.com", clone.Host)
	}
	if got := lookupCalls.Load(); got != 0 {
		t.Errorf("lookup calls = %d, want none", got)
	}
	if got := tokenCalls.Load(); got != 1 {
		t.Errorf("token calls = %d, want one", got)
	}
}

func TestCloneSpecsResolvedInstallation(t *testing.T) {
	now := time.Date(2026, 12, 2, 12, 0, 0, 0, time.UTC)
	key := testGitHubAppKey(t)
	credentials := testGitHubAppCredentials(t, "123456", key)

	var lookupCalls, tokenCalls atomic.Int64
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.Method == http.MethodGet && r.URL.Path == "/repos/zon/octoba/installation":
			lookupCalls.Add(1)
			_, _ = fmt.Fprint(w, `{"id":456}`)
		case r.Method == http.MethodPost && r.URL.Path == "/app/installations/456/access_tokens":
			tokenCalls.Add(1)
			_, _ = fmt.Fprint(w, `{"token":"resolved-token","expires_at":"2026-12-02T13:00:00Z"}`)
		default:
			t.Errorf("unexpected request %s %s", r.Method, r.URL.Path)
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer server.Close()

	app := &GitHubApp{
		Credentials: credentials,
		Client:      server.Client(),
		BaseURL:     server.URL,
		Clock:       fixedWorkClock{now: now},
	}
	clones, err := cloneSpecs(context.Background(), []config.Repo{{
		URI: "https://github.com/zon/octoba.git",
		Dir: "octoba",
	}}, "/workspace", t.TempDir(), app)
	if err != nil {
		t.Fatalf("cloneSpecs() error = %v", err)
	}

	if len(clones) != 1 {
		t.Fatalf("clones = %+v, want one repository", clones)
	}
	if clones[0].Token != "resolved-token" {
		t.Errorf("token = %q, want resolved-token", clones[0].Token)
	}
	if got := lookupCalls.Load(); got != 1 {
		t.Errorf("lookup calls = %d, want one", got)
	}
	if got := tokenCalls.Load(); got != 1 {
		t.Errorf("token calls = %d, want one", got)
	}
}

func TestCloneSpecsMixedTransports(t *testing.T) {
	now := time.Date(2026, 12, 2, 12, 0, 0, 0, time.UTC)
	key := testGitHubAppKey(t)
	credentials := testGitHubAppCredentials(t, "123456", key)

	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost || r.URL.Path != "/app/installations/7890/access_tokens" {
			t.Errorf("unexpected request %s %s", r.Method, r.URL.Path)
			w.WriteHeader(http.StatusNotFound)
			return
		}
		_, _ = fmt.Fprint(w, `{"token":"https-token","expires_at":"2026-12-02T13:00:00Z"}`)
	}))
	defer server.Close()

	app := &GitHubApp{
		Credentials: credentials,
		Client:      server.Client(),
		BaseURL:     server.URL,
		Clock:       fixedWorkClock{now: now},
	}
	gitDir := t.TempDir()
	privateKey := filepath.Join(gitDir, GitPrivateKeyFile)
	if err := os.WriteFile(privateKey, []byte("key"), 0o600); err != nil {
		t.Fatalf("write private key: %v", err)
	}

	clones, err := cloneSpecs(context.Background(), []config.Repo{
		{URI: "github.com/zon/octoba", Dir: "octoba"},
		{
			URI:                  "https://github.com/zon/other",
			Dir:                  "other",
			GitHubInstallationID: "7890",
		},
	}, "/workspace", gitDir, app)
	if err != nil {
		t.Fatalf("cloneSpecs() error = %v", err)
	}

	if len(clones) != 2 {
		t.Fatalf("clones = %+v, want two repositories", clones)
	}
	if clones[0].URL != "git@github.com:zon/octoba" || clones[0].Transport != config.SSHTransport {
		t.Errorf("SSH clone = %+v", clones[0])
	}
	if clones[0].PrivateKey != privateKey {
		t.Errorf("SSH private key = %q, want %q", clones[0].PrivateKey, privateKey)
	}
	if clones[1].URL != "https://github.com/zon/other" || clones[1].Transport != config.HTTPSTransport {
		t.Errorf("HTTPS clone = %+v", clones[1])
	}
	if clones[1].Token != "https-token" {
		t.Errorf("HTTPS token = %q, want https-token", clones[1].Token)
	}
	if clones[1].PrivateKey != "" {
		t.Errorf("HTTPS private key = %q, want none", clones[1].PrivateKey)
	}
}

func TestCloneSpecsMissingSSHPrivateKey(t *testing.T) {
	_, err := cloneSpecs(context.Background(), []config.Repo{{
		URI: "github.com/zon/octoba",
		Dir: "octoba",
	}}, "/workspace", t.TempDir(), nil)
	if err == nil || !strings.Contains(err.Error(), "read SSH private key") {
		t.Fatalf("cloneSpecs() error = %v, want a missing SSH private key error", err)
	}
}

func TestCloneSpecsKnownHostsStatError(t *testing.T) {
	gitDir := t.TempDir()
	privateKey := filepath.Join(gitDir, GitPrivateKeyFile)
	if err := os.WriteFile(privateKey, []byte("key"), 0o600); err != nil {
		t.Fatalf("write private key: %v", err)
	}
	knownHosts := filepath.Join(gitDir, GitKnownHostsFile)
	if err := os.Symlink(knownHosts, knownHosts); err != nil {
		t.Fatalf("create known hosts symlink loop: %v", err)
	}

	_, err := cloneSpecs(context.Background(), []config.Repo{{
		URI: "github.com/zon/octoba",
		Dir: "octoba",
	}}, "/workspace", gitDir, nil)
	if err == nil || !strings.Contains(err.Error(), "read SSH known hosts") {
		t.Fatalf("cloneSpecs() error = %v, want an SSH known hosts error", err)
	}
}

func TestCloneSpecsMissingKnownHostsIsOptional(t *testing.T) {
	gitDir := t.TempDir()
	privateKey := filepath.Join(gitDir, GitPrivateKeyFile)
	if err := os.WriteFile(privateKey, []byte("key"), 0o600); err != nil {
		t.Fatalf("write private key: %v", err)
	}

	clones, err := cloneSpecs(context.Background(), []config.Repo{{
		URI: "github.com/zon/octoba",
		Dir: "octoba",
	}}, "/workspace", gitDir, nil)
	if err != nil {
		t.Fatalf("cloneSpecs() error = %v", err)
	}
	if len(clones) != 1 {
		t.Fatalf("clones = %+v, want one repository", clones)
	}
	if clones[0].KnownHosts != "" {
		t.Errorf("known hosts = %q, want empty", clones[0].KnownHosts)
	}
}

func TestCloneSpecsHTTPSWithoutCredentials(t *testing.T) {
	_, err := cloneSpecs(context.Background(), []config.Repo{{
		URI: "https://github.com/zon/octoba",
		Dir: "octoba",
	}}, "/workspace", t.TempDir(), nil)
	if err == nil || !strings.Contains(err.Error(), "GitHub App credentials are missing") {
		t.Fatalf("cloneSpecs() error = %v, want a missing GitHub App credentials error", err)
	}
}

func TestCloneSpecsInstallationLookupFailure(t *testing.T) {
	now := time.Date(2026, 12, 2, 12, 0, 0, 0, time.UTC)
	key := testGitHubAppKey(t)
	credentials := testGitHubAppCredentials(t, "123456", key)

	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusNotFound)
	}))
	defer server.Close()

	app := &GitHubApp{
		Credentials: credentials,
		Client:      server.Client(),
		BaseURL:     server.URL,
		Clock:       fixedWorkClock{now: now},
	}
	_, err := cloneSpecs(context.Background(), []config.Repo{{
		URI: "https://github.com/zon/octoba",
		Dir: "octoba",
	}}, "/workspace", t.TempDir(), app)
	if err == nil || !strings.Contains(err.Error(), "resolve installation") {
		t.Fatalf("cloneSpecs() error = %v, want an installation lookup error", err)
	}
}

func TestCloneSpecsTokenExchangeFailure(t *testing.T) {
	now := time.Date(2026, 12, 2, 12, 0, 0, 0, time.UTC)
	key := testGitHubAppKey(t)
	credentials := testGitHubAppCredentials(t, "123456", key)

	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusUnauthorized)
	}))
	defer server.Close()

	app := &GitHubApp{
		Credentials: credentials,
		Client:      server.Client(),
		BaseURL:     server.URL,
		Clock:       fixedWorkClock{now: now},
	}
	_, err := cloneSpecs(context.Background(), []config.Repo{{
		URI:                  "https://github.com/zon/octoba",
		Dir:                  "octoba",
		GitHubInstallationID: "7890",
	}}, "/workspace", t.TempDir(), app)
	if err == nil ||
		!strings.Contains(err.Error(), "mint installation token") ||
		!strings.Contains(err.Error(), "401") {
		t.Fatalf("cloneSpecs() error = %v, want a token exchange error", err)
	}
}

func TestGitClonerRedactsTrimmedToken(t *testing.T) {
	const token = "installation-token-secret"
	binDir := t.TempDir()
	script := "#!/bin/sh\necho \"fatal: token " + token + " rejected\" >&2\nexit 1\n"
	if err := os.WriteFile(filepath.Join(binDir, "git"), []byte(script), 0o755); err != nil {
		t.Fatalf("write fake git: %v", err)
	}
	t.Setenv("PATH", binDir+string(os.PathListSeparator)+os.Getenv("PATH"))

	err := (GitCloner{}).Clone(context.Background(), Clone{
		URL:       "https://github.com/zon/octoba",
		Directory: filepath.Join(t.TempDir(), "octoba"),
		Transport: config.HTTPSTransport,
		Host:      "github.com",
		Token:     "\n  " + token + " \n",
	})
	if err == nil {
		t.Fatal("Clone() error = nil, want a clone failure")
	}
	if strings.Contains(err.Error(), token) {
		t.Errorf("Clone() error = %q, want the token redacted", err)
	}
	if !strings.Contains(err.Error(), "***") {
		t.Errorf("Clone() error = %q, want a redaction marker", err)
	}
}

func TestRedactToken(t *testing.T) {
	const token = "installation-token-secret"
	got := redactToken("clone failed with "+token, token)
	if strings.Contains(got, token) {
		t.Errorf("redactToken() = %q, want the token removed", got)
	}
	if got != "clone failed with ***" {
		t.Errorf("redactToken() = %q, want the redacted text", got)
	}
}

func TestCloneCommandAppliesGitIdentity(t *testing.T) {
	privateKey := filepath.Join(t.TempDir(), GitPrivateKeyFile)
	if err := os.WriteFile(privateKey, []byte("key"), 0o600); err != nil {
		t.Fatalf("write private key: %v", err)
	}
	t.Setenv("GIT_AUTHOR_NAME", "image")
	t.Setenv("GIT_COMMITTER_NAME", "image")
	t.Setenv("GIT_AUTHOR_EMAIL", "image@example.com")
	t.Setenv("GIT_COMMITTER_EMAIL", "image@example.com")

	tests := []struct {
		name  string
		clone Clone
	}{
		{
			name: "ssh",
			clone: Clone{
				URL:        "git@github.com:zon/octoba",
				Directory:  filepath.Join(t.TempDir(), "octoba"),
				PrivateKey: privateKey,
				GitName:    "octocat",
				GitEmail:   "octocat@example.com",
			},
		},
		{
			name: "https",
			clone: Clone{
				URL:       "https://github.com/zon/octoba",
				Directory: filepath.Join(t.TempDir(), "octoba"),
				Host:      "github.com",
				Token:     "token",
				GitName:   "octocat",
				GitEmail:  "octocat@example.com",
			},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			command, cleanup, err := cloneCommand(context.Background(), tt.clone)
			if err != nil {
				t.Fatalf("cloneCommand() error = %v", err)
			}
			defer cleanup()

			want := map[string]string{
				"GIT_AUTHOR_NAME":     "octocat",
				"GIT_COMMITTER_NAME":  "octocat",
				"GIT_AUTHOR_EMAIL":    "octocat@example.com",
				"GIT_COMMITTER_EMAIL": "octocat@example.com",
			}
			for name, value := range want {
				if got := environmentValue(command.Env, name); got != value {
					t.Errorf("%s = %q, want %q", name, got, value)
				}
			}
		})
	}
}
