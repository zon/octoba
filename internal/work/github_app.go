package work

import (
	"context"
	"crypto/rsa"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/golang-jwt/jwt/v5"
	"github.com/zon/octoba/internal/config"
)

const (
	// GitHubAppIDFile is the GitHub App ID file in GitDir.
	GitHubAppIDFile = "github-app-id"
	// GitHubAppPrivateKeyFile is the GitHub App private key file in GitDir.
	GitHubAppPrivateKeyFile = "github-app-private-key"

	githubAPIVersion        = "2026-03-10"
	githubJWTExpiry         = 9 * time.Minute
	githubHTTPTimeout       = 30 * time.Second
	githubTokenExpiryMargin = 5 * time.Minute
)

var githubHTTPClient = &http.Client{Timeout: githubHTTPTimeout}

// GitHubAppCredentials are the mounted GitHub App credentials.
type GitHubAppCredentials struct {
	AppID      int64
	PrivateKey *rsa.PrivateKey
}

// LoadGitHubAppCredentials reads the GitHub App ID and private key from dir.
func LoadGitHubAppCredentials(dir string) (GitHubAppCredentials, error) {
	idPath := filepath.Join(dir, GitHubAppIDFile)
	idData, err := os.ReadFile(idPath)
	if err != nil {
		return GitHubAppCredentials{}, fmt.Errorf("read %s %q: %w", GitHubAppIDFile, idPath, err)
	}
	appID, err := strconv.ParseInt(strings.TrimSpace(string(idData)), 10, 64)
	if err != nil || appID <= 0 {
		return GitHubAppCredentials{}, fmt.Errorf(
			"%s %q: %q is not a positive integer",
			GitHubAppIDFile,
			idPath,
			strings.TrimSpace(string(idData)),
		)
	}

	keyPath := filepath.Join(dir, GitHubAppPrivateKeyFile)
	keyData, err := os.ReadFile(keyPath)
	if err != nil {
		return GitHubAppCredentials{}, fmt.Errorf("read %s %q: %w", GitHubAppPrivateKeyFile, keyPath, err)
	}
	privateKey, err := jwt.ParseRSAPrivateKeyFromPEM(keyData)
	if err != nil {
		return GitHubAppCredentials{}, fmt.Errorf("parse %s %q: %w", GitHubAppPrivateKeyFile, keyPath, err)
	}

	return GitHubAppCredentials{AppID: appID, PrivateKey: privateKey}, nil
}

type githubTokenKey struct {
	baseURL        string
	installationID int64
}

type githubTokenEntry struct {
	token     string
	expiresAt time.Time
}

type githubInstallationKey struct {
	baseURL string
	path    string
}

// GitHubApp mints installation tokens for a GitHub App.
type GitHubApp struct {
	Credentials GitHubAppCredentials
	Client      *http.Client
	BaseURL     string
	Clock       Clock

	mu            sync.Mutex
	tokens        map[githubTokenKey]githubTokenEntry
	tokenLocks    map[githubTokenKey]*sync.Mutex
	installations map[githubInstallationKey]int64
}

// NewGitHubApp returns a GitHub App client that caches installation tokens.
func NewGitHubApp(credentials GitHubAppCredentials) *GitHubApp {
	return &GitHubApp{Credentials: credentials}
}

// Token returns an installation token for the repository.
func (a *GitHubApp) Token(ctx context.Context, repo config.Repo) (string, error) {
	if a == nil {
		return "", fmt.Errorf("github app: client is nil")
	}
	if a.Credentials.AppID <= 0 || a.Credentials.PrivateKey == nil {
		return "", fmt.Errorf("github app: credentials are incomplete")
	}

	baseURL, err := a.baseURL(repo)
	if err != nil {
		return "", err
	}
	installationID, err := a.installationID(ctx, repo, baseURL)
	if err != nil {
		return "", err
	}

	key := githubTokenKey{baseURL: baseURL, installationID: installationID}
	lock := a.tokenLock(key)
	lock.Lock()
	defer lock.Unlock()

	a.mu.Lock()
	entry, ok := a.tokens[key]
	a.mu.Unlock()
	if ok && a.now().Before(entry.expiresAt.Add(-githubTokenExpiryMargin)) {
		return entry.token, nil
	}

	token, expiresAt, err := a.installationToken(ctx, baseURL, installationID)
	if err != nil {
		return "", fmt.Errorf("mint installation token for %s: %w", repo.URI, err)
	}

	a.mu.Lock()
	if a.tokens == nil {
		a.tokens = make(map[githubTokenKey]githubTokenEntry)
	}
	a.tokens[key] = githubTokenEntry{token: token, expiresAt: expiresAt}
	a.mu.Unlock()
	return token, nil
}

func (a *GitHubApp) tokenLock(key githubTokenKey) *sync.Mutex {
	a.mu.Lock()
	defer a.mu.Unlock()
	if a.tokenLocks == nil {
		a.tokenLocks = make(map[githubTokenKey]*sync.Mutex)
	}
	if a.tokenLocks[key] == nil {
		a.tokenLocks[key] = &sync.Mutex{}
	}
	return a.tokenLocks[key]
}

func (a *GitHubApp) installationID(ctx context.Context, repo config.Repo, baseURL string) (int64, error) {
	if value := strings.TrimSpace(repo.GitHubInstallationID); value != "" {
		id, err := strconv.ParseInt(value, 10, 64)
		if err != nil || id <= 0 {
			return 0, fmt.Errorf("githubInstallationId %q is not a positive integer", repo.GitHubInstallationID)
		}
		return id, nil
	}

	path, err := repositoryPath(repo)
	if err != nil {
		return 0, err
	}

	key := githubInstallationKey{baseURL: baseURL, path: path}
	a.mu.Lock()
	cached, ok := a.installations[key]
	a.mu.Unlock()
	if ok {
		return cached, nil
	}

	token, err := a.jwt()
	if err != nil {
		return 0, err
	}

	var response struct {
		ID int64 `json:"id"`
	}
	if err := a.request(ctx, http.MethodGet, baseURL+"/repos/"+path+"/installation", token, &response); err != nil {
		return 0, fmt.Errorf("resolve installation for %s: %w", repo.URI, err)
	}
	if response.ID <= 0 {
		return 0, fmt.Errorf("resolve installation for %s: response has no installation id", repo.URI)
	}

	a.mu.Lock()
	if a.installations == nil {
		a.installations = make(map[githubInstallationKey]int64)
	}
	a.installations[key] = response.ID
	a.mu.Unlock()
	return response.ID, nil
}

func (a *GitHubApp) installationToken(
	ctx context.Context,
	baseURL string,
	installationID int64,
) (string, time.Time, error) {
	token, err := a.jwt()
	if err != nil {
		return "", time.Time{}, err
	}

	endpoint := fmt.Sprintf("%s/app/installations/%d/access_tokens", baseURL, installationID)
	var response struct {
		Token     string    `json:"token"`
		ExpiresAt time.Time `json:"expires_at"`
	}
	if err := a.request(ctx, http.MethodPost, endpoint, token, &response); err != nil {
		return "", time.Time{}, err
	}
	if strings.TrimSpace(response.Token) == "" {
		return "", time.Time{}, fmt.Errorf("installation token response is empty")
	}
	return response.Token, response.ExpiresAt, nil
}

func (a *GitHubApp) jwt() (string, error) {
	now := a.now()
	claims := jwt.MapClaims{
		"iat": now.Unix(),
		"exp": now.Add(githubJWTExpiry).Unix(),
		"iss": a.Credentials.AppID,
	}
	signed, err := jwt.NewWithClaims(jwt.SigningMethodRS256, claims).SignedString(a.Credentials.PrivateKey)
	if err != nil {
		return "", fmt.Errorf("sign GitHub App JWT: %w", err)
	}
	return signed, nil
}

func (a *GitHubApp) request(ctx context.Context, method, endpoint, token string, out any) error {
	request, err := http.NewRequestWithContext(ctx, method, endpoint, nil)
	if err != nil {
		return fmt.Errorf("%s %s: %w", method, endpoint, err)
	}
	request.Header.Set("Accept", "application/vnd.github+json")
	request.Header.Set("Authorization", "Bearer "+token)
	request.Header.Set("X-GitHub-Api-Version", githubAPIVersion)

	client := a.Client
	if client == nil {
		client = githubHTTPClient
	}
	response, err := client.Do(request)
	if err != nil {
		return fmt.Errorf("%s %s: %w", method, endpoint, err)
	}
	defer response.Body.Close()

	if response.StatusCode < http.StatusOK || response.StatusCode >= http.StatusMultipleChoices {
		return fmt.Errorf("%s %s: %s", method, endpoint, response.Status)
	}
	if out == nil {
		_, _ = io.Copy(io.Discard, response.Body)
		return nil
	}
	if err := json.NewDecoder(response.Body).Decode(out); err != nil {
		return fmt.Errorf("%s %s: decode response: %w", method, endpoint, err)
	}
	return nil
}

func (a *GitHubApp) baseURL(repo config.Repo) (string, error) {
	if value := strings.TrimRight(strings.TrimSpace(a.BaseURL), "/"); value != "" {
		return value, nil
	}

	host, _, err := repo.HostPath()
	if err != nil {
		return "", fmt.Errorf("repository %q: %w", repo.URI, err)
	}
	if host != "github.com" {
		return "", fmt.Errorf(
			"repository %q: host %q requires an explicit GitHub API base URL",
			repo.URI,
			host,
		)
	}
	return "https://api.github.com", nil
}

func (a *GitHubApp) now() time.Time {
	if a.Clock == nil {
		return time.Now()
	}
	return a.Clock.Now()
}

func repositoryPath(repo config.Repo) (string, error) {
	_, path, err := repo.HostPath()
	if err != nil {
		return "", fmt.Errorf("repository %q: %w", repo.URI, err)
	}

	path = strings.TrimSuffix(path, ".git")
	segments := strings.Split(path, "/")
	if len(segments) != 2 {
		return "", fmt.Errorf("repository %q: path %q must have two segments", repo.URI, path)
	}
	for index, segment := range segments {
		if segment == "" || segment == "." || segment == ".." {
			return "", fmt.Errorf("repository %q: path %q has an invalid segment", repo.URI, path)
		}
		segments[index] = url.PathEscape(segment)
	}
	return strings.Join(segments, "/"), nil
}
