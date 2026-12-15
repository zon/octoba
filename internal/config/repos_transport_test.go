package config

import (
	"strings"
	"testing"
)

func TestLoadResolvesRepoTransportAndDirectory(t *testing.T) {
	tests := []struct {
		name    string
		uri     string
		want    Transport
		wantDir string
	}{
		{name: "bare host and path", uri: "github.com/zon/octoba", want: TransportSSH, wantDir: "octoba"},
		{name: "git at host and path", uri: "git@github.com:zon/octoba.git", want: TransportSSH, wantDir: "octoba"},
		{name: "ssh URL", uri: "ssh://github.com/zon/octoba", want: TransportSSH, wantDir: "octoba"},
		{name: "ssh URL with user", uri: "ssh://git@github.com/zon/octoba.git", want: TransportSSH, wantDir: "octoba"},
		{name: "https URL", uri: "https://github.com/zon/octoba", want: TransportHTTPS, wantDir: "octoba"},
		{name: "https URL with git suffix", uri: "https://gitlab.com/group/project.git", want: TransportHTTPS, wantDir: "project"},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			root := t.TempDir()
			writeFile(t, root, ".octoba/config.yaml", `namespace: shop
repos:
  - uri: `+tt.uri+`
triggers:
  orders.created:
    command: [run]
`)

			set, err := Load(root)
			if err != nil {
				t.Fatalf("Load() error = %v", err)
			}

			repo := set.Configs[0].Repos[0]
			if repo.Transport != tt.want {
				t.Errorf("transport = %q, want %q", repo.Transport, tt.want)
			}
			if repo.Dir != tt.wantDir {
				t.Errorf("dir = %q, want %q", repo.Dir, tt.wantDir)
			}
		})
	}
}

func TestLoadAcceptsHTTPSRepoWithInstallationID(t *testing.T) {
	tests := []struct {
		name  string
		value string
	}{
		{name: "quoted", value: `"7890"`},
		{name: "plain", value: `7890`},
		{name: "whitespace", value: `" 7890 "`},
		{name: "leading plus", value: `"+7890"`},
		{name: "leading zeros", value: `"007890"`},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			root := t.TempDir()
			writeFile(t, root, ".octoba/config.yaml", `namespace: shop
repos:
  - uri: https://github.com/zon/octoba.git
    githubInstallationId: `+tt.value+`
triggers:
  orders.created:
    command: [run]
`)

			set, err := Load(root)
			if err != nil {
				t.Fatalf("Load() error = %v", err)
			}

			repo := set.Configs[0].Repos[0]
			if repo.Transport != TransportHTTPS {
				t.Errorf("transport = %q, want %q", repo.Transport, TransportHTTPS)
			}
			if repo.Dir != "octoba" {
				t.Errorf("dir = %q, want %q", repo.Dir, "octoba")
			}
			if repo.GitHubInstallationID != "7890" {
				t.Errorf("githubInstallationId = %q, want %q", repo.GitHubInstallationID, "7890")
			}
		})
	}
}

func TestLoadRejectsUnsupportedRepoURIScheme(t *testing.T) {
	tests := []struct {
		name   string
		uri    string
		scheme string
	}{
		{name: "plain HTTP", uri: "http://github.com/zon/octoba", scheme: "http"},
		{name: "FTP", uri: "ftp://github.com/zon/octoba", scheme: "ftp"},
		{name: "git", uri: "git://github.com/zon/octoba", scheme: "git"},
		{name: "file", uri: "file:///zon/octoba", scheme: "file"},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			root := t.TempDir()
			writeFile(t, root, ".octoba/config.yaml", `namespace: shop
repos:
  - uri: `+tt.uri+`
triggers:
  orders.created:
    command: [run]
`)

			err := loadRepoError(t, root)
			if err.Field != "repos[0].uri" {
				t.Errorf("error field = %q, want %q", err.Field, "repos[0].uri")
			}
			if !strings.Contains(err.Error(), tt.scheme) {
				t.Errorf("error %q does not name scheme %q", err, tt.scheme)
			}
		})
	}
}

func TestLoadRejectsInvalidGitHubInstallationID(t *testing.T) {
	tests := []struct {
		name  string
		value string
	}{
		{name: "non-numeric", value: `"abc"`},
		{name: "zero", value: `"0"`},
		{name: "negative", value: `"-1"`},
		{name: "empty", value: `""`},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			root := t.TempDir()
			writeFile(t, root, ".octoba/config.yaml", `namespace: shop
repos:
  - uri: https://github.com/zon/octoba
    githubInstallationId: `+tt.value+`
triggers:
  orders.created:
    command: [run]
`)

			err := loadRepoError(t, root)
			if err.Field != "repos[0].githubInstallationId" {
				t.Errorf("error field = %q, want %q", err.Field, "repos[0].githubInstallationId")
			}
			if !strings.Contains(err.Error(), "positive integer") {
				t.Errorf("error %q does not mention a positive integer", err)
			}
		})
	}
}

func TestLoadRejectsGitHubInstallationIDOnSSHRepo(t *testing.T) {
	uris := []string{
		"github.com/zon/octoba",
		"git@github.com:zon/octoba",
		"ssh://github.com/zon/octoba",
	}

	for _, uri := range uris {
		t.Run(uri, func(t *testing.T) {
			root := t.TempDir()
			writeFile(t, root, ".octoba/config.yaml", `namespace: shop
repos:
  - uri: `+uri+`
    githubInstallationId: "7890"
triggers:
  orders.created:
    command: [run]
`)

			err := loadRepoError(t, root)
			if err.Field != "repos[0].githubInstallationId" {
				t.Errorf("error field = %q, want %q", err.Field, "repos[0].githubInstallationId")
			}
			if !strings.Contains(err.Error(), "HTTPS") {
				t.Errorf("error %q does not name HTTPS repositories", err)
			}
		})
	}
}
