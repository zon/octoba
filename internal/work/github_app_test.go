package work

import (
	"context"
	"crypto/rand"
	"crypto/rsa"
	"crypto/x509"
	"encoding/pem"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/golang-jwt/jwt/v5"
	"github.com/zon/octoba/internal/config"
)

func TestGitHubAppUsesPinnedInstallation(t *testing.T) {
	now := time.Date(2026, 12, 2, 12, 0, 0, 0, time.UTC)
	key := testGitHubAppKey(t)
	credentials := testGitHubAppCredentials(t, "123456", key)

	var tokenCalls atomic.Int64
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.Method == http.MethodPost && r.URL.Path == "/app/installations/7890/access_tokens":
			tokenCalls.Add(1)
			checkGitHubAppJWT(t, r, &key.PublicKey, 123456, now)
			_, _ = fmt.Fprint(w, `{"token":"pinned-token","expires_at":"2026-12-02T13:00:00Z"}`)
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
	token, err := app.Token(context.Background(), config.Repo{
		URI:                  "https://github.com/zon/octoba",
		Transport:            config.HTTPSTransport,
		GitHubInstallationID: "7890",
	})
	if err != nil {
		t.Fatalf("Token() error = %v", err)
	}
	if token != "pinned-token" {
		t.Errorf("token = %q, want pinned-token", token)
	}
	if got := tokenCalls.Load(); got != 1 {
		t.Errorf("token calls = %d, want one", got)
	}
}

func TestGitHubAppResolvesInstallation(t *testing.T) {
	now := time.Date(2026, 12, 2, 12, 0, 0, 0, time.UTC)
	key := testGitHubAppKey(t)
	credentials := testGitHubAppCredentials(t, "123456", key)

	var lookupCalls, tokenCalls atomic.Int64
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.Method == http.MethodGet && r.URL.Path == "/repos/zon/octoba/installation":
			lookupCalls.Add(1)
			checkGitHubAppJWT(t, r, &key.PublicKey, 123456, now)
			_, _ = fmt.Fprint(w, `{"id":456}`)
		case r.Method == http.MethodPost && r.URL.Path == "/app/installations/456/access_tokens":
			tokenCalls.Add(1)
			checkGitHubAppJWT(t, r, &key.PublicKey, 123456, now)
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
	token, err := app.Token(context.Background(), config.Repo{
		URI:       "https://github.com/zon/octoba.git",
		Transport: config.HTTPSTransport,
	})
	if err != nil {
		t.Fatalf("Token() error = %v", err)
	}
	if token != "resolved-token" {
		t.Errorf("token = %q, want resolved-token", token)
	}
	cached, err := app.Token(context.Background(), config.Repo{
		URI:       "https://github.com/zon/octoba",
		Transport: config.HTTPSTransport,
	})
	if err != nil {
		t.Fatalf("Token() with cached installation error = %v", err)
	}
	if cached != token {
		t.Errorf("cached token = %q, want %q", cached, token)
	}
	if got := lookupCalls.Load(); got != 1 {
		t.Errorf("lookup calls = %d, want one", got)
	}
	if got := tokenCalls.Load(); got != 1 {
		t.Errorf("token calls = %d, want one", got)
	}
}

func TestGitHubAppSharesTokenForInstallation(t *testing.T) {
	now := time.Date(2026, 12, 2, 12, 0, 0, 0, time.UTC)
	key := testGitHubAppKey(t)
	credentials := testGitHubAppCredentials(t, "123456", key)

	var lookupCalls, tokenCalls atomic.Int64
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.Method == http.MethodGet && r.URL.Path == "/repos/zon/resolved/installation":
			lookupCalls.Add(1)
			_, _ = fmt.Fprint(w, `{"id":456}`)
		case r.Method == http.MethodPost && r.URL.Path == "/app/installations/456/access_tokens":
			tokenCalls.Add(1)
			_, _ = fmt.Fprint(w, `{"token":"shared-token","expires_at":"2026-12-02T13:00:00Z"}`)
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
	pinned, err := app.Token(context.Background(), config.Repo{
		URI:                  "https://github.com/zon/pinned",
		Transport:            config.HTTPSTransport,
		GitHubInstallationID: "456",
	})
	if err != nil {
		t.Fatalf("Token() for pinned repo error = %v", err)
	}
	resolved, err := app.Token(context.Background(), config.Repo{
		URI:       "https://github.com/zon/resolved",
		Transport: config.HTTPSTransport,
	})
	if err != nil {
		t.Fatalf("Token() for resolved repo error = %v", err)
	}
	if pinned != "shared-token" || resolved != pinned {
		t.Errorf("tokens = %q and %q, want the shared installation token", pinned, resolved)
	}
	if got := lookupCalls.Load(); got != 1 {
		t.Errorf("lookup calls = %d, want one", got)
	}
	if got := tokenCalls.Load(); got != 1 {
		t.Errorf("token calls = %d, want one", got)
	}
}

func TestGitHubAppRefreshesTokenNearExpiry(t *testing.T) {
	now := time.Date(2026, 12, 2, 12, 0, 0, 0, time.UTC)
	key := testGitHubAppKey(t)
	credentials := testGitHubAppCredentials(t, "123456", key)

	var tokenCalls atomic.Int64
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost || r.URL.Path != "/app/installations/7890/access_tokens" {
			t.Errorf("unexpected request %s %s", r.Method, r.URL.Path)
			w.WriteHeader(http.StatusNotFound)
			return
		}
		call := tokenCalls.Add(1)
		_, _ = fmt.Fprintf(
			w,
			`{"token":"token-%d","expires_at":"2026-12-02T13:00:00Z"}`,
			call,
		)
	}))
	defer server.Close()

	app := &GitHubApp{
		Credentials: credentials,
		Client:      server.Client(),
		BaseURL:     server.URL,
		Clock:       fixedWorkClock{now: now},
	}
	repo := config.Repo{
		URI:                  "https://github.com/zon/octoba",
		Transport:            config.HTTPSTransport,
		GitHubInstallationID: "7890",
	}

	first, err := app.Token(context.Background(), repo)
	if err != nil {
		t.Fatalf("Token() error = %v", err)
	}
	if first != "token-1" {
		t.Errorf("first token = %q, want token-1", first)
	}

	app.Clock = fixedWorkClock{now: now.Add(54 * time.Minute)}
	cached, err := app.Token(context.Background(), repo)
	if err != nil {
		t.Fatalf("Token() error = %v", err)
	}
	if cached != first {
		t.Errorf("cached token = %q, want %q", cached, first)
	}
	if got := tokenCalls.Load(); got != 1 {
		t.Errorf("token calls = %d, want one", got)
	}

	app.Clock = fixedWorkClock{now: now.Add(56 * time.Minute)}
	refreshed, err := app.Token(context.Background(), repo)
	if err != nil {
		t.Fatalf("Token() error = %v", err)
	}
	if refreshed != "token-2" {
		t.Errorf("refreshed token = %q, want token-2", refreshed)
	}
	if got := tokenCalls.Load(); got != 2 {
		t.Errorf("token calls = %d, want two", got)
	}
}

func TestGitHubAppCoalescesConcurrentTokenMints(t *testing.T) {
	now := time.Date(2026, 12, 2, 12, 0, 0, 0, time.UTC)
	key := testGitHubAppKey(t)
	credentials := testGitHubAppCredentials(t, "123456", key)

	var tokenCalls atomic.Int64
	entered := make(chan struct{})
	release := make(chan struct{})
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost || r.URL.Path != "/app/installations/7890/access_tokens" {
			t.Errorf("unexpected request %s %s", r.Method, r.URL.Path)
			w.WriteHeader(http.StatusNotFound)
			return
		}
		if tokenCalls.Add(1) == 1 {
			close(entered)
			<-release
		}
		_, _ = fmt.Fprint(w, `{"token":"shared-token","expires_at":"2026-12-02T13:00:00Z"}`)
	}))
	defer server.Close()

	app := &GitHubApp{
		Credentials: credentials,
		Client:      server.Client(),
		BaseURL:     server.URL,
		Clock:       fixedWorkClock{now: now},
	}
	repo := config.Repo{
		URI:                  "https://github.com/zon/octoba",
		Transport:            config.HTTPSTransport,
		GitHubInstallationID: "7890",
	}

	const workers = 8
	start := make(chan struct{})
	errs := make(chan error, workers)
	tokens := make(chan string, workers)
	var wg sync.WaitGroup
	for range workers {
		wg.Add(1)
		go func() {
			defer wg.Done()
			<-start
			token, err := app.Token(context.Background(), repo)
			if err != nil {
				errs <- err
				return
			}
			tokens <- token
		}()
	}
	close(start)
	<-entered
	time.Sleep(10 * time.Millisecond)
	close(release)
	wg.Wait()
	close(errs)
	close(tokens)

	for err := range errs {
		t.Errorf("Token() error = %v", err)
	}
	count := 0
	for token := range tokens {
		count++
		if token != "shared-token" {
			t.Errorf("token = %q, want shared-token", token)
		}
	}
	if count != workers {
		t.Errorf("tokens = %d, want %d", count, workers)
	}
	if got := tokenCalls.Load(); got != 1 {
		t.Errorf("token calls = %d, want one", got)
	}
}

func TestLoadGitHubAppCredentialsRejectsMalformedPEM(t *testing.T) {
	dir := t.TempDir()
	writeTestFile(t, dir, GitHubAppIDFile, "123456")
	writeTestFile(t, dir, GitHubAppPrivateKeyFile, "not a private key")

	_, err := LoadGitHubAppCredentials(dir)
	if err == nil || !strings.Contains(err.Error(), GitHubAppPrivateKeyFile) {
		t.Fatalf("LoadGitHubAppCredentials() error = %v, want a malformed %s error", err, GitHubAppPrivateKeyFile)
	}
}

func TestLoadGitHubAppCredentialsRejectsMalformedAppID(t *testing.T) {
	key := testGitHubAppKey(t)
	for _, value := range []string{"abc", "0", "-1", ""} {
		t.Run(value, func(t *testing.T) {
			dir := t.TempDir()
			writeTestFile(t, dir, GitHubAppIDFile, value)
			writeTestFile(t, dir, GitHubAppPrivateKeyFile, testGitHubAppPEM(key))

			_, err := LoadGitHubAppCredentials(dir)
			if err == nil ||
				!strings.Contains(err.Error(), GitHubAppIDFile) ||
				!strings.Contains(err.Error(), "positive integer") {
				t.Fatalf("LoadGitHubAppCredentials() error = %v, want a malformed %s error", err, GitHubAppIDFile)
			}
		})
	}
}

func TestGitHubAppInstallationLookupErrors(t *testing.T) {
	now := time.Date(2026, 12, 2, 12, 0, 0, 0, time.UTC)
	key := testGitHubAppKey(t)
	credentials := testGitHubAppCredentials(t, "123456", key)

	tests := []struct {
		name    string
		handler http.HandlerFunc
	}{
		{
			name: "status",
			handler: func(w http.ResponseWriter, r *http.Request) {
				w.WriteHeader(http.StatusNotFound)
			},
		},
		{
			name: "invalid JSON",
			handler: func(w http.ResponseWriter, r *http.Request) {
				_, _ = fmt.Fprint(w, "not JSON")
			},
		},
		{
			name: "missing ID",
			handler: func(w http.ResponseWriter, r *http.Request) {
				_, _ = fmt.Fprint(w, `{}`)
			},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var tokenCalls atomic.Int64
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				switch {
				case r.Method == http.MethodGet && r.URL.Path == "/repos/zon/octoba/installation":
					tt.handler(w, r)
				case r.Method == http.MethodPost:
					tokenCalls.Add(1)
					_, _ = fmt.Fprint(w, `{"token":"should-not-be-used","expires_at":"2026-12-02T13:00:00Z"}`)
				default:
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
			_, err := app.Token(context.Background(), config.Repo{
				URI:       "https://github.com/zon/octoba",
				Transport: config.HTTPSTransport,
			})
			if err == nil || !strings.Contains(err.Error(), "resolve installation") {
				t.Fatalf("Token() error = %v, want an installation lookup error", err)
			}
			if got := tokenCalls.Load(); got != 0 {
				t.Errorf("token calls = %d, want none after a lookup error", got)
			}
		})
	}
}

func TestGitHubAppTokenErrors(t *testing.T) {
	now := time.Date(2026, 12, 2, 12, 0, 0, 0, time.UTC)
	key := testGitHubAppKey(t)
	credentials := testGitHubAppCredentials(t, "123456", key)

	tests := []struct {
		name    string
		handler http.HandlerFunc
		want    string
	}{
		{
			name: "status",
			handler: func(w http.ResponseWriter, r *http.Request) {
				w.WriteHeader(http.StatusUnauthorized)
			},
			want: "401",
		},
		{
			name: "invalid JSON",
			handler: func(w http.ResponseWriter, r *http.Request) {
				_, _ = fmt.Fprint(w, "not JSON")
			},
			want: "decode response",
		},
		{
			name: "missing token",
			handler: func(w http.ResponseWriter, r *http.Request) {
				_, _ = fmt.Fprint(w, `{}`)
			},
			want: "token response is empty",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if r.Method != http.MethodPost || r.URL.Path != "/app/installations/7890/access_tokens" {
					t.Errorf("unexpected request %s %s", r.Method, r.URL.Path)
					w.WriteHeader(http.StatusNotFound)
					return
				}
				tt.handler(w, r)
			}))
			defer server.Close()

			app := &GitHubApp{
				Credentials: credentials,
				Client:      server.Client(),
				BaseURL:     server.URL,
				Clock:       fixedWorkClock{now: now},
			}
			_, err := app.Token(context.Background(), config.Repo{
				URI:                  "https://github.com/zon/octoba",
				Transport:            config.HTTPSTransport,
				GitHubInstallationID: "7890",
			})
			if err == nil || !strings.Contains(err.Error(), "mint installation token") || !strings.Contains(err.Error(), tt.want) {
				t.Fatalf("Token() error = %v, want a token error containing %q", err, tt.want)
			}
		})
	}
}

func TestGitHubAppRedactsTokenInErrors(t *testing.T) {
	now := time.Date(2026, 12, 2, 12, 0, 0, 0, time.UTC)
	key := testGitHubAppKey(t)
	credentials := testGitHubAppCredentials(t, "123456", key)

	const secret = "installation-token-secret"
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusInternalServerError)
		_, _ = fmt.Fprintf(w, `{"message":"failed with %s"}`, secret)
	}))
	defer server.Close()

	app := &GitHubApp{
		Credentials: credentials,
		Client:      server.Client(),
		BaseURL:     server.URL,
		Clock:       fixedWorkClock{now: now},
	}
	_, err := app.Token(context.Background(), config.Repo{
		URI:                  "https://github.com/zon/octoba",
		Transport:            config.HTTPSTransport,
		GitHubInstallationID: "7890",
	})
	if err == nil {
		t.Fatal("Token() error = nil, want a token error")
	}
	if strings.Contains(err.Error(), secret) {
		t.Errorf("error %q holds the token", err)
	}
}

func TestRepositoryPath(t *testing.T) {
	tests := []struct {
		name    string
		uri     string
		want    string
		wantErr bool
	}{
		{name: "repository", uri: "https://github.com/zon/octoba", want: "zon/octoba"},
		{name: "git suffix", uri: "https://github.com/zon/octoba.git", want: "zon/octoba"},
		{name: "missing repository", uri: "https://github.com/zon", wantErr: true},
		{name: "extra segment", uri: "https://github.com/zon/octoba/extra", wantErr: true},
		{name: "empty segment", uri: "https://github.com/zon//octoba", wantErr: true},
		{name: "dot segment", uri: "https://github.com/zon/.", wantErr: true},
		{name: "dot dot segment", uri: "https://github.com/zon/..", wantErr: true},
		{name: "traversal", uri: "https://github.com/zon/../../apps/installations/1", wantErr: true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, err := repositoryPath(config.Repo{URI: tt.uri})
			if tt.wantErr {
				if err == nil {
					t.Fatalf("repositoryPath() = %q, want an error", got)
				}
				return
			}
			if err != nil {
				t.Fatalf("repositoryPath() error = %v", err)
			}
			if got != tt.want {
				t.Errorf("repositoryPath() = %q, want %q", got, tt.want)
			}
		})
	}
}

func TestGitHubAppDefaultClientTimesOut(t *testing.T) {
	now := time.Date(2026, 12, 2, 12, 0, 0, 0, time.UTC)
	key := testGitHubAppKey(t)
	credentials := testGitHubAppCredentials(t, "123456", key)

	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		time.Sleep(200 * time.Millisecond)
		_, _ = fmt.Fprint(w, `{"token":"late-token","expires_at":"2026-12-02T13:00:00Z"}`)
	}))
	defer server.Close()

	original := githubHTTPClient
	if original.Timeout <= 0 {
		t.Fatalf("default GitHub client timeout = %s, want a positive timeout", original.Timeout)
	}
	githubHTTPClient = &http.Client{Timeout: 20 * time.Millisecond}
	defer func() { githubHTTPClient = original }()

	app := &GitHubApp{
		Credentials: credentials,
		BaseURL:     server.URL,
		Clock:       fixedWorkClock{now: now},
	}
	_, err := app.Token(context.Background(), config.Repo{
		URI:                  "https://github.com/zon/octoba",
		Transport:            config.HTTPSTransport,
		GitHubInstallationID: "7890",
	})
	if err == nil || !strings.Contains(err.Error(), "mint installation token") {
		t.Fatalf("Token() error = %v, want a timeout error", err)
	}
}

func TestGitHubAppBaseURLUsesGitHubHost(t *testing.T) {
	key := testGitHubAppKey(t)
	credentials := testGitHubAppCredentials(t, "123456", key)

	tests := []struct {
		name    string
		uri     string
		baseURL string
		want    string
		wantErr bool
	}{
		{
			name: "github.com",
			uri:  "https://github.com/zon/octoba",
			want: "https://api.github.com",
		},
		{
			name:    "explicit base URL",
			uri:     "https://github.example.com/zon/octoba",
			baseURL: "https://github.example.com/api/v3",
			want:    "https://github.example.com/api/v3",
		},
		{
			name:    "unexpected host",
			uri:     "https://evil.example/zon/octoba",
			wantErr: true,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			app := &GitHubApp{Credentials: credentials, BaseURL: tt.baseURL}
			got, err := app.baseURL(config.Repo{URI: tt.uri})
			if tt.wantErr {
				if err == nil || !strings.Contains(err.Error(), "explicit GitHub API base URL") {
					t.Fatalf("baseURL() error = %v, want an explicit base URL error", err)
				}
				return
			}
			if err != nil {
				t.Fatalf("baseURL() error = %v", err)
			}
			if got != tt.want {
				t.Errorf("baseURL() = %q, want %q", got, tt.want)
			}
		})
	}
}

func TestGitHubAppRejectsUnexpectedHost(t *testing.T) {
	key := testGitHubAppKey(t)
	credentials := testGitHubAppCredentials(t, "123456", key)

	app := &GitHubApp{
		Credentials: credentials,
		Clock:       fixedWorkClock{now: time.Date(2026, 12, 2, 12, 0, 0, 0, time.UTC)},
	}
	_, err := app.Token(context.Background(), config.Repo{
		URI:                  "https://evil.example/zon/octoba",
		Transport:            config.HTTPSTransport,
		GitHubInstallationID: "7890",
	})
	if err == nil || !strings.Contains(err.Error(), "explicit GitHub API base URL") {
		t.Fatalf("Token() error = %v, want an explicit base URL error", err)
	}
}

type fixedWorkClock struct {
	now time.Time
}

func (c fixedWorkClock) Now() time.Time {
	return c.now
}

func testGitHubAppKey(t *testing.T) *rsa.PrivateKey {
	t.Helper()

	key, err := rsa.GenerateKey(rand.Reader, 2048)
	if err != nil {
		t.Fatalf("generate RSA key: %v", err)
	}
	return key
}

func testGitHubAppCredentials(t *testing.T, appID string, key *rsa.PrivateKey) GitHubAppCredentials {
	t.Helper()

	dir := t.TempDir()
	writeTestFile(t, dir, GitHubAppIDFile, appID)
	writeTestFile(t, dir, GitHubAppPrivateKeyFile, testGitHubAppPEM(key))
	credentials, err := LoadGitHubAppCredentials(dir)
	if err != nil {
		t.Fatalf("LoadGitHubAppCredentials() error = %v", err)
	}
	return credentials
}

func testGitHubAppPEM(key *rsa.PrivateKey) string {
	return string(pem.EncodeToMemory(&pem.Block{
		Type:  "RSA PRIVATE KEY",
		Bytes: x509.MarshalPKCS1PrivateKey(key),
	}))
}

func writeTestFile(t *testing.T, dir, name, data string) {
	t.Helper()

	path := filepath.Join(dir, name)
	if err := os.WriteFile(path, []byte(data), 0o600); err != nil {
		t.Fatalf("write %q: %v", path, err)
	}
}

func checkGitHubAppJWT(t *testing.T, request *http.Request, publicKey *rsa.PublicKey, appID int64, now time.Time) {
	t.Helper()

	authorization := request.Header.Get("Authorization")
	if !strings.HasPrefix(authorization, "Bearer ") {
		t.Errorf("Authorization = %q, want a bearer token", authorization)
		return
	}
	raw := strings.TrimPrefix(authorization, "Bearer ")

	token, err := jwt.Parse(raw, func(token *jwt.Token) (any, error) {
		if token.Method.Alg() != "RS256" {
			return nil, fmt.Errorf("signing method = %q, want RS256", token.Method.Alg())
		}
		return publicKey, nil
	}, jwt.WithoutClaimsValidation())
	if err != nil || !token.Valid {
		t.Errorf("parse JWT: %v", err)
		return
	}

	claims, ok := token.Claims.(jwt.MapClaims)
	if !ok {
		t.Errorf("claims = %T, want MapClaims", token.Claims)
		return
	}
	if got := claims["iss"]; got != float64(appID) {
		t.Errorf("iss = %v, want %d", got, appID)
	}
	issued, ok := claims["iat"].(float64)
	if !ok || int64(issued) != now.Unix() {
		t.Errorf("iat = %v, want %d", claims["iat"], now.Unix())
	}
	expires, ok := claims["exp"].(float64)
	if !ok || int64(expires) <= int64(issued) {
		t.Errorf("exp = %v, want a time after iat", claims["exp"])
	}
	if int64(expires) > now.Add(10*time.Minute).Unix() {
		t.Errorf("exp = %v, want no more than 10 minutes ahead", claims["exp"])
	}
}
