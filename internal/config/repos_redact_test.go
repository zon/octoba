package config

import (
	"strings"
	"testing"
)

func TestRedactRepoURI(t *testing.T) {
	tests := []struct {
		name string
		raw  string
		want string
	}{
		{name: "bare host and path", raw: "github.com/zon/octoba", want: "github.com/zon/octoba"},
		{name: "scp-like userinfo", raw: "git@github.com:zon/octoba", want: "github.com:zon/octoba"},
		{name: "https userinfo", raw: "https://user:secret@github.com/zon/octoba", want: "https://github.com/zon/octoba"},
		{name: "https token userinfo", raw: "https://x-access-token:secret@github.com/zon/octoba", want: "https://github.com/zon/octoba"},
		{name: "https query", raw: "https://github.com/zon/octoba?token=secret", want: "https://github.com/zon/octoba"},
		{name: "https userinfo query and fragment", raw: "https://user:secret@github.com/zon/octoba?token=secret#fragment", want: "https://github.com/zon/octoba"},
		{name: "ssh userinfo", raw: "ssh://git@github.com/zon/octoba", want: "ssh://github.com/zon/octoba"},
		{name: "bare query", raw: "github.com/zon/octoba?token=secret", want: "github.com/zon/octoba"},
		{name: "invalid URI", raw: "https://user:secret@github.com/%zz", want: "***"},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := redactRepoURI(tt.raw); got != tt.want {
				t.Errorf("redactRepoURI(%q) = %q, want %q", tt.raw, got, tt.want)
			}
		})
	}
}

func TestLoadRepoErrorsRedactCredentials(t *testing.T) {
	tests := []struct {
		name    string
		repos   string
		field   string
		want    []string
		secrets []string
	}{
		{
			name:    "unsupported scheme",
			repos:   `  - uri: "http://x-access-token:ghs_secret@github.com/zon/octoba?token=ghs_query"`,
			field:   "repos[0].uri",
			want:    []string{"invalid uri", "http://github.com/zon/octoba", "unsupported scheme"},
			secrets: []string{"x-access-token", "ghs_secret", "ghs_query"},
		},
		{
			name:    "missing path",
			repos:   `  - uri: "https://x-access-token:ghs_secret@github.com?token=ghs_query"`,
			field:   "repos[0].uri",
			want:    []string{"invalid uri", "https://github.com", "missing path"},
			secrets: []string{"x-access-token", "ghs_secret", "ghs_query"},
		},
		{
			name:    "invalid URL",
			repos:   `  - uri: "https://x-access-token:ghs_secret@github.com/%zz"`,
			field:   "repos[0].uri",
			want:    []string{"invalid uri", "***"},
			secrets: []string{"x-access-token", "ghs_secret"},
		},
		{
			name:    "https userinfo",
			repos:   `  - uri: "https://x-access-token:ghs_secret@github.com/zon/octoba"`,
			field:   "repos[0].uri",
			want:    []string{"invalid uri", "https://github.com/zon/octoba", "userinfo"},
			secrets: []string{"x-access-token", "ghs_secret"},
		},
		{
			name:    "https query",
			repos:   `  - uri: "https://github.com/zon/octoba?token=ghs_query"`,
			field:   "repos[0].uri",
			want:    []string{"invalid uri", "https://github.com/zon/octoba", "query"},
			secrets: []string{"ghs_query"},
		},
		{
			name:    "https fragment",
			repos:   `  - uri: "https://github.com/zon/octoba#ghs_fragment"`,
			field:   "repos[0].uri",
			want:    []string{"invalid uri", "https://github.com/zon/octoba", "fragment"},
			secrets: []string{"ghs_fragment"},
		},
		{
			name: "invalid dir",
			repos: `  - uri: "ghs_secret@github.com:zon/octoba"
    dir: ".."`,
			field:   "repos[0].dir",
			want:    []string{"github.com:zon/octoba", "is not a path segment"},
			secrets: []string{"ghs_secret"},
		},
		{
			name: "duplicate dir",
			repos: `  - uri: "ghs_secret@github.com:zon/octoba"
    dir: service
  - uri: "ghs_other@gitlab.com:group/project"
    dir: service`,
			field:   "repos[1].dir",
			want:    []string{"github.com:zon/octoba", "gitlab.com:group/project", "service"},
			secrets: []string{"ghs_secret", "ghs_other"},
		},
		{
			name: "several working dirs",
			repos: `  - uri: "ghs_secret@github.com:zon/octoba"
    workingDir: true
  - uri: "ghs_other@gitlab.com:group/project"
    workingDir: true`,
			field:   "repos[1].workingDir",
			want:    []string{"github.com:zon/octoba", "gitlab.com:group/project", "workingDir"},
			secrets: []string{"ghs_secret", "ghs_other"},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			root := t.TempDir()
			writeFile(t, root, ".octoba/config.yaml", `namespace: shop
repos:
`+tt.repos+`
triggers:
  orders.created:
    command: [run]
`)

			err := loadRepoError(t, root)
			if err.Field != tt.field {
				t.Errorf("error field = %q, want %q", err.Field, tt.field)
			}
			for _, want := range tt.want {
				if !strings.Contains(err.Error(), want) {
					t.Errorf("error %q does not contain %q", err, want)
				}
			}
			for _, secret := range tt.secrets {
				if strings.Contains(err.Error(), secret) {
					t.Errorf("error %q leaks %q", err, secret)
				}
			}
		})
	}
}
