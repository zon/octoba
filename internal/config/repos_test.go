package config

import (
	"errors"
	"slices"
	"strings"
	"testing"
)

func TestLoadResolvesRepos(t *testing.T) {
	root := t.TempDir()
	writeFile(t, root, ".octoba/config.yaml", `namespace: shop
repos:
  - uri: github.com/zon/octoba
  - uri: github.com/zon/service.git
    dir: service
    branch: dev
    workingDir: true
  - uri: https://gitlab.com/group/project.git
  - uri: git@github.com:zon/other.git
triggers:
  orders.created:
    command: [run]
`)

	set, err := Load(root)
	if err != nil {
		t.Fatalf("Load() error = %v", err)
	}

	got := set.Configs[0].Repos
	want := []Repo{
		{URI: "github.com/zon/octoba", Dir: "octoba"},
		{URI: "github.com/zon/service.git", Dir: "service", Branch: "dev", WorkingDir: true},
		{URI: "https://gitlab.com/group/project.git", Dir: "project"},
		{URI: "git@github.com:zon/other.git", Dir: "other"},
	}
	if len(got) != len(want) {
		t.Fatalf("repos = %+v, want %+v", got, want)
	}
	for index := range want {
		if got[index].URI != want[index].URI ||
			got[index].Dir != want[index].Dir ||
			got[index].Branch != want[index].Branch ||
			got[index].WorkingDir != want[index].WorkingDir {
			t.Errorf("repos[%d] = %+v, want %+v", index, got[index], want[index])
		}
	}
}

func TestLoadSharesReposWithEveryWorkflow(t *testing.T) {
	root := t.TempDir()
	writeFile(t, root, ".octoba/config.yaml", `namespace: shop
repos:
  - uri: github.com/zon/octoba
triggers:
  orders.created:
    command: [run]
  orders.shipped:
    command: [ship]
`)

	set, err := Load(root)
	if err != nil {
		t.Fatalf("Load() error = %v", err)
	}

	config := set.Configs[0]
	for _, workflow := range config.Triggers {
		if !slices.Equal(workflow.Repos, config.Repos) {
			t.Errorf("workflow %q repos = %+v, want %+v", workflow.Name, workflow.Repos, config.Repos)
		}
	}
}

func TestLoadAcceptsConfigWithoutRepos(t *testing.T) {
	root := t.TempDir()
	writeFile(t, root, ".octoba/config.yaml", `namespace: shop
triggers:
  orders.created:
    command: [run]
`)

	set, err := Load(root)
	if err != nil {
		t.Fatalf("Load() error = %v", err)
	}

	if got := len(set.Configs[0].Repos); got != 0 {
		t.Errorf("repos length = %d, want 0", got)
	}
}

func TestLoadRejectsInvalidRepoDir(t *testing.T) {
	tests := []struct {
		name    string
		dirLine string
		uri     string
		wantErr string
	}{
		{name: "empty", dirLine: `dir: ""`, uri: "github.com/zon/octoba", wantErr: "dir is empty"},
		{name: "dot", dirLine: `dir: "."`, uri: "github.com/zon/octoba", wantErr: `dir "." is not a path segment`},
		{name: "dot dot", dirLine: `dir: ".."`, uri: "github.com/zon/octoba", wantErr: `dir ".." is not a path segment`},
		{name: "slash", dirLine: `dir: "nested/repo"`, uri: "github.com/zon/octoba", wantErr: "contains a path separator"},
		{name: "backslash", dirLine: `dir: "nested\\repo"`, uri: "github.com/zon/octoba", wantErr: "contains a path separator"},
		{name: "leading whitespace", dirLine: `dir: " octoba"`, uri: "github.com/zon/octoba", wantErr: "leading or trailing whitespace"},
		{name: "trailing whitespace", dirLine: `dir: "octoba "`, uri: "github.com/zon/octoba", wantErr: "leading or trailing whitespace"},
		{name: "empty default", uri: "github.com/zon/.git", wantErr: "dir is empty"},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			root := t.TempDir()
			writeFile(t, root, ".octoba/config.yaml", `namespace: shop
repos:
  - uri: `+tt.uri+`
    `+tt.dirLine+`
triggers:
  orders.created:
    command: [run]
`)

			err := loadRepoError(t, root)
			if err.Field != "repos[0].dir" {
				t.Errorf("error field = %q, want %q", err.Field, "repos[0].dir")
			}
			if !strings.Contains(err.Error(), tt.uri) {
				t.Errorf("error %q does not name repo %q", err, tt.uri)
			}
			if !strings.Contains(err.Error(), tt.wantErr) {
				t.Errorf("error %q does not contain %q", err, tt.wantErr)
			}
		})
	}
}

func TestLoadRejectsDuplicateRepoDir(t *testing.T) {
	tests := []struct {
		name    string
		repos   string
		first   string
		second  string
		wantDir string
	}{
		{
			name: "explicit",
			repos: `  - uri: github.com/zon/octoba
    dir: service
  - uri: gitlab.com/group/project
    dir: service`,
			first:   "github.com/zon/octoba",
			second:  "gitlab.com/group/project",
			wantDir: "service",
		},
		{
			name: "default",
			repos: `  - uri: github.com/zon/octoba
  - uri: gitlab.com/group/octoba`,
			first:   "github.com/zon/octoba",
			second:  "gitlab.com/group/octoba",
			wantDir: "octoba",
		},
		{
			name: "explicit and default",
			repos: `  - uri: github.com/zon/octoba
  - uri: github.com/zon/service
    dir: octoba`,
			first:   "github.com/zon/octoba",
			second:  "github.com/zon/service",
			wantDir: "octoba",
		},
		{
			name: "case variant",
			repos: `  - uri: github.com/zon/octoba
    dir: Service
  - uri: gitlab.com/group/project
    dir: service`,
			first:   "github.com/zon/octoba",
			second:  "gitlab.com/group/project",
			wantDir: "service",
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
			if err.Field != "repos[1].dir" {
				t.Errorf("error field = %q, want %q", err.Field, "repos[1].dir")
			}
			for _, repo := range []string{tt.first, tt.second, tt.wantDir} {
				if !strings.Contains(err.Error(), repo) {
					t.Errorf("error %q does not name %q", err, repo)
				}
			}
		})
	}
}

func TestLoadRejectsSeveralWorkingDirs(t *testing.T) {
	first := "github.com/zon/octoba"
	second := "gitlab.com/group/project"

	root := t.TempDir()
	writeFile(t, root, ".octoba/config.yaml", `namespace: shop
repos:
  - uri: `+first+`
    workingDir: true
  - uri: `+second+`
    workingDir: true
triggers:
  orders.created:
    command: [run]
`)

	err := loadRepoError(t, root)
	if err.Field != "repos[1].workingDir" {
		t.Errorf("error field = %q, want %q", err.Field, "repos[1].workingDir")
	}
	for _, repo := range []string{first, second} {
		if !strings.Contains(err.Error(), repo) {
			t.Errorf("error %q does not name repo %q", err, repo)
		}
	}
	if !strings.Contains(err.Error(), "workingDir") {
		t.Errorf("error %q does not name workingDir", err)
	}
}

func loadRepoError(t *testing.T, root string) *Error {
	t.Helper()

	_, err := Load(root)
	if err == nil {
		t.Fatal("Load() error = nil, want an error")
	}

	var configErr *Error
	if !errors.As(err, &configErr) {
		t.Fatalf("Load() error = %T %v, want *Error", err, err)
	}
	if configErr.File != ".octoba/config.yaml" {
		t.Errorf("error file = %q, want %q", configErr.File, ".octoba/config.yaml")
	}
	return configErr
}

func TestLoadRejectsInvalidRepoURI(t *testing.T) {
	tests := []struct {
		name    string
		uri     string
		wantErr string
	}{
		{name: "empty", uri: "", wantErr: "required"},
		{name: "missing path", uri: "github.com", wantErr: "missing path"},
		{name: "missing host", uri: "/zon/octoba", wantErr: "missing host"},
		{name: "URL missing host", uri: "https:///zon/octoba", wantErr: "missing host"},
		{name: "URL missing path", uri: "https://github.com/", wantErr: "missing path"},
		{name: "HTTPS userinfo", uri: "https://user:token@github.com/zon/octoba", wantErr: "userinfo is not allowed"},
		{name: "SSH userinfo", uri: "ssh://user@github.com/zon/octoba", wantErr: "userinfo is not allowed"},
		{name: "SSH password", uri: "ssh://git:token@github.com/zon/octoba", wantErr: "userinfo is not allowed"},
		{name: "HTTPS query", uri: "https://github.com/zon/octoba?token=secret", wantErr: "query is not allowed"},
		{name: "SSH query", uri: "ssh://git@github.com/zon/octoba?token=secret", wantErr: "query is not allowed"},
		{name: "HTTPS fragment", uri: "https://github.com/zon/octoba#main", wantErr: "fragment is not allowed"},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			root := t.TempDir()
			writeFile(t, root, ".octoba/config.yaml", `namespace: shop
repos:
  - uri: "`+tt.uri+`"
triggers:
  orders.created:
    command: [run]
`)

			_, err := Load(root)
			if err == nil {
				t.Fatal("Load() error = nil, want an error")
			}

			var configErr *Error
			if !errors.As(err, &configErr) {
				t.Fatalf("Load() error = %T %v, want *Error", err, err)
			}
			if configErr.File != ".octoba/config.yaml" {
				t.Errorf("error file = %q, want %q", configErr.File, ".octoba/config.yaml")
			}
			if configErr.Field != "repos[0].uri" {
				t.Errorf("error field = %q, want %q", configErr.Field, "repos[0].uri")
			}
			if !strings.Contains(err.Error(), tt.wantErr) {
				t.Errorf("error %q does not contain %q", err, tt.wantErr)
			}
		})
	}
}
