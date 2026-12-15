package repository

import (
	"os/exec"
	"strings"
	"testing"
)

func TestResolveExplicitRepository(t *testing.T) {
	tests := []struct {
		name       string
		repo       string
		annotation string
		prefix     string
	}{
		{
			name:       "host and path",
			repo:       "github.com/zon/octoba",
			annotation: "github.com/zon/octoba",
			prefix:     "zon-octoba-",
		},
		{
			name:       "https origin",
			repo:       "https://github.com/zon/octoba.git",
			annotation: "github.com/zon/octoba",
			prefix:     "zon-octoba-",
		},
		{
			name:       "ssh origin",
			repo:       "git@github.com:zon/octoba.git",
			annotation: "github.com/zon/octoba",
			prefix:     "zon-octoba-",
		},
		{
			name:       "uppercase path",
			repo:       "github.com/Zon/Octoba",
			annotation: "github.com/Zon/Octoba",
			prefix:     "zon-octoba-",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			identity, err := Resolve(t.TempDir(), tt.repo)
			if err != nil {
				t.Fatalf("Resolve() error = %v", err)
			}

			if identity.Annotation != tt.annotation {
				t.Errorf("Annotation = %q, want %q", identity.Annotation, tt.annotation)
			}
			if !strings.HasPrefix(identity.Identifier, tt.prefix) {
				t.Errorf("Identifier = %q, want prefix %q", identity.Identifier, tt.prefix)
			}
			hash := strings.TrimPrefix(identity.Identifier, tt.prefix)
			if len(hash) != 8 {
				t.Errorf("hash = %q, want 8 characters", hash)
			}
			if len(identity.Identifier) > 63 {
				t.Errorf("Identifier = %q, length %d exceeds 63", identity.Identifier, len(identity.Identifier))
			}
		})
	}
}

func TestResolveIsStableAcrossOriginForms(t *testing.T) {
	forms := []string{
		"github.com/zon/octoba",
		"https://github.com/zon/octoba.git",
		"git@github.com:zon/octoba.git",
		"github.com:zon/octoba.git",
	}

	var want Identity
	for i, form := range forms {
		identity, err := Resolve(t.TempDir(), form)
		if err != nil {
			t.Fatalf("Resolve(%q) error = %v", form, err)
		}
		if i == 0 {
			want = identity
			continue
		}
		if identity != want {
			t.Errorf("Resolve(%q) = %+v, want %+v", form, identity, want)
		}
	}
}

func TestResolveHashesFullHostAndPath(t *testing.T) {
	github, err := Resolve(t.TempDir(), "github.com/zon/octoba")
	if err != nil {
		t.Fatalf("Resolve(github) error = %v", err)
	}
	gitlab, err := Resolve(t.TempDir(), "gitlab.com/zon/octoba")
	if err != nil {
		t.Fatalf("Resolve(gitlab) error = %v", err)
	}

	if github.Identifier == gitlab.Identifier {
		t.Errorf("identifiers match for different hosts: %q", github.Identifier)
	}
}

func TestResolveTruncatesLongPath(t *testing.T) {
	tests := []struct {
		name     string
		path     string
		wantPath string
	}{
		{
			name:     "exact path limit",
			path:     strings.Repeat("a", 54),
			wantPath: strings.Repeat("a", 54),
		},
		{
			name:     "one past path limit",
			path:     strings.Repeat("a", 55),
			wantPath: strings.Repeat("a", 54),
		},
		{
			name:     "far past path limit",
			path:     strings.Repeat("a", 100),
			wantPath: strings.Repeat("a", 54),
		},
		{
			name:     "truncation ends on a separator",
			path:     strings.Repeat("a", 53) + "/" + strings.Repeat("b", 10),
			wantPath: strings.Repeat("a", 53),
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			repo := "github.com/" + tt.path
			identity, err := Resolve(t.TempDir(), repo)
			if err != nil {
				t.Fatalf("Resolve() error = %v", err)
			}

			if identity.Annotation != repo {
				t.Errorf("Annotation = %q, want %q", identity.Annotation, repo)
			}
			if !strings.HasPrefix(identity.Identifier, tt.wantPath+"-") {
				t.Errorf("Identifier = %q, want prefix %q", identity.Identifier, tt.wantPath+"-")
			}
			hash := strings.TrimPrefix(identity.Identifier, tt.wantPath+"-")
			if len(hash) != 8 {
				t.Errorf("hash = %q, want 8 characters", hash)
			}
			if len(identity.Identifier) > 63 {
				t.Errorf("Identifier = %q, length %d exceeds 63", identity.Identifier, len(identity.Identifier))
			}
		})
	}
}

func TestResolveLongPathsKeepDifferentHashes(t *testing.T) {
	first, err := Resolve(t.TempDir(), "github.com/"+strings.Repeat("a", 60))
	if err != nil {
		t.Fatalf("Resolve(first) error = %v", err)
	}
	second, err := Resolve(t.TempDir(), "github.com/"+strings.Repeat("a", 59)+"b")
	if err != nil {
		t.Fatalf("Resolve(second) error = %v", err)
	}

	if first.Identifier == second.Identifier {
		t.Errorf("identifiers match for different raw paths: %q", first.Identifier)
	}
}

func TestResolveUsesGitOrigin(t *testing.T) {
	root := t.TempDir()
	runGit(t, root, "init", "--quiet")
	runGit(t, root, "remote", "add", "origin", "git@github.com:zon/octoba.git")

	identity, err := Resolve(root, "")
	if err != nil {
		t.Fatalf("Resolve() error = %v", err)
	}

	if identity.Annotation != "github.com/zon/octoba" {
		t.Errorf("Annotation = %q, want %q", identity.Annotation, "github.com/zon/octoba")
	}
	if !strings.HasPrefix(identity.Identifier, "zon-octoba-") {
		t.Errorf("Identifier = %q, want prefix %q", identity.Identifier, "zon-octoba-")
	}
	hash := strings.TrimPrefix(identity.Identifier, "zon-octoba-")
	if len(hash) != 8 {
		t.Errorf("hash = %q, want 8 characters", hash)
	}
	if len(identity.Identifier) > 63 {
		t.Errorf("Identifier = %q, length %d exceeds 63", identity.Identifier, len(identity.Identifier))
	}
}

func TestResolveExplicitRepositoryOverridesOrigin(t *testing.T) {
	root := t.TempDir()
	runGit(t, root, "init", "--quiet")
	runGit(t, root, "remote", "add", "origin", "git@github.com:zon/octoba.git")

	identity, err := Resolve(root, "github.com/zon/other")
	if err != nil {
		t.Fatalf("Resolve() error = %v", err)
	}

	if identity.Annotation != "github.com/zon/other" {
		t.Errorf("Annotation = %q, want %q", identity.Annotation, "github.com/zon/other")
	}
	if !strings.HasPrefix(identity.Identifier, "zon-other-") {
		t.Errorf("Identifier = %q, want prefix %q", identity.Identifier, "zon-other-")
	}
}

func TestResolveRejectsMissingOrigin(t *testing.T) {
	tests := []struct {
		name string
		root func(t *testing.T) string
	}{
		{
			name: "not a Git repository",
			root: func(t *testing.T) string {
				return t.TempDir()
			},
		},
		{
			name: "no origin",
			root: func(t *testing.T) string {
				root := t.TempDir()
				runGit(t, root, "init", "--quiet")
				return root
			},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			_, err := Resolve(tt.root(t), "")
			if err == nil {
				t.Fatal("Resolve() error = nil, want an error")
			}
		})
	}
}

func TestResolveRejectsInvalidRepository(t *testing.T) {
	tests := []struct {
		name string
		repo string
	}{
		{name: "empty", repo: ""},
		{name: "host only", repo: "github.com"},
		{name: "path only", repo: "/zon/octoba"},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			_, err := Resolve(t.TempDir(), tt.repo)
			if err == nil {
				t.Fatal("Resolve() error = nil, want an error")
			}
		})
	}
}

func runGit(t *testing.T, dir string, args ...string) {
	t.Helper()

	cmd := exec.Command("git", append([]string{"-C", dir}, args...)...)
	if output, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("git %s error = %v\n%s", strings.Join(args, " "), err, output)
	}
}
