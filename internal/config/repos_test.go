package config

import (
	"errors"
	"slices"
	"strings"
	"testing"
)

func TestLoadResolvesRepos(t *testing.T) {
	root := t.TempDir()
	writeFile(t, root, ".octoba/orders.yaml", `namespace: shop
repos:
  - uri: github.com/zon/octoba
  - uri: github.com/zon/service.git
    dir: service
    workingDir: true
  - uri: https://gitlab.com/group/project.git
  - uri: git@github.com:zon/other.git
workflows:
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
		{URI: "github.com/zon/service.git", Dir: "service", WorkingDir: true},
		{URI: "https://gitlab.com/group/project.git", Dir: "project"},
		{URI: "git@github.com:zon/other.git", Dir: "other"},
	}
	if len(got) != len(want) {
		t.Fatalf("repos = %+v, want %+v", got, want)
	}
	for index := range want {
		if got[index].URI != want[index].URI ||
			got[index].Dir != want[index].Dir ||
			got[index].WorkingDir != want[index].WorkingDir {
			t.Errorf("repos[%d] = %+v, want %+v", index, got[index], want[index])
		}
	}
}

func TestLoadSharesReposWithEveryWorkflow(t *testing.T) {
	root := t.TempDir()
	writeFile(t, root, ".octoba/orders.yaml", `namespace: shop
repos:
  - uri: github.com/zon/octoba
workflows:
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
	for _, workflow := range config.Workflows {
		if !slices.Equal(workflow.Repos, config.Repos) {
			t.Errorf("workflow %q repos = %+v, want %+v", workflow.Name, workflow.Repos, config.Repos)
		}
	}
}

func TestLoadAcceptsConfigWithoutRepos(t *testing.T) {
	root := t.TempDir()
	writeFile(t, root, ".octoba/orders.yaml", `namespace: shop
workflows:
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
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			root := t.TempDir()
			writeFile(t, root, ".octoba/orders.yaml", `namespace: shop
repos:
  - uri: "`+tt.uri+`"
workflows:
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
			if configErr.File != ".octoba/orders.yaml" {
				t.Errorf("error file = %q, want %q", configErr.File, ".octoba/orders.yaml")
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
