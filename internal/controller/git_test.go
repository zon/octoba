package controller

import (
	"context"
	"encoding/json"
	"strings"
	"testing"

	"github.com/zon/octoba/internal/apply"
	"github.com/zon/octoba/internal/config"
)

func TestRenderResourcesIncludesGitIdentityInEveryWorkConfigMap(t *testing.T) {
	cfg := testConfig()
	cfg.Spec.Git = &config.Git{User: config.GitUser{
		Name:  "octocat",
		Email: "octocat@example.com",
	}}
	cfg.Spec.Schedule = []apply.OctobaWorkflow{{
		Name:    "weekday-report",
		Cron:    "0 9 * * 1-5",
		Command: []string{"./report.sh"},
	}}

	rendered, err := RenderResources(cfg, testCluster())
	if err != nil {
		t.Fatalf("RenderResources() error = %v", err)
	}
	if len(rendered.WorkConfigMaps) != 3 {
		t.Fatalf("Work ConfigMaps = %d, want 3", len(rendered.WorkConfigMaps))
	}
	for _, configMap := range rendered.WorkConfigMaps {
		work := readWorkConfig(t, configMap)
		if work.Git.User.Name != "octocat" || work.Git.User.Email != "octocat@example.com" {
			t.Errorf("work ConfigMap %q git = %+v, want octocat identity", configMap.Name, work.Git)
		}
	}
}

func TestRenderResourcesUsesDefaultGitIdentityWhenOmitted(t *testing.T) {
	cfg := testConfig()
	cfg.Spec.Git = nil

	rendered, err := RenderResources(cfg, testCluster())
	if err != nil {
		t.Fatalf("RenderResources() error = %v", err)
	}
	for _, configMap := range rendered.WorkConfigMaps {
		work := readWorkConfig(t, configMap)
		if work.Git.User.Name != config.DefaultGitUserName {
			t.Errorf("work ConfigMap %q git.user.name = %q, want %q", configMap.Name, work.Git.User.Name, config.DefaultGitUserName)
		}
		if work.Git.User.Email != config.DefaultGitUserEmail {
			t.Errorf("work ConfigMap %q git.user.email = %q, want %q", configMap.Name, work.Git.User.Email, config.DefaultGitUserEmail)
		}
	}
}

func TestReconcileRejectsEmptyGitIdentity(t *testing.T) {
	tests := []struct {
		name string
		git  string
		want string
	}{
		{
			name: "empty name",
			git:  `{"git":{"user":{"name":""}}}`,
			want: "spec.git.user.name",
		},
		{
			name: "whitespace name",
			git:  `{"git":{"user":{"name":"   "}}}`,
			want: "spec.git.user.name",
		},
		{
			name: "empty email",
			git:  `{"git":{"user":{"email":""}}}`,
			want: "spec.git.user.email",
		},
		{
			name: "whitespace email",
			git:  `{"git":{"user":{"email":"   "}}}`,
			want: "spec.git.user.email",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			cfg := testConfig()
			if err := json.Unmarshal([]byte(tt.git), &cfg.Spec); err != nil {
				t.Fatalf("decode spec git: %v", err)
			}
			store := &memoryStore{}
			status := &memoryStatus{}

			err := testReconciler(store, testSecrets(cfg), status).Reconcile(context.Background(), cfg)
			if err == nil {
				t.Fatal("Reconcile() error = nil, want an invalid Git identity")
			}
			assertReady(t, status.last, "False", ReasonInvalid)
			assertMessage(t, status.last, tt.want)
			if len(store.creates) != 0 {
				t.Errorf("creates = %d, want 0", len(store.creates))
			}
		})
	}
}

func TestRenderResourcesUsesPartialGitIdentityOverride(t *testing.T) {
	cfg := testConfig()
	cfg.Spec.Git = &config.Git{User: config.GitUser{Name: "octocat"}}

	rendered, err := RenderResources(cfg, testCluster())
	if err != nil {
		t.Fatalf("RenderResources() error = %v", err)
	}
	for _, configMap := range rendered.WorkConfigMaps {
		work := readWorkConfig(t, configMap)
		if work.Git.User.Name != "octocat" {
			t.Errorf("work ConfigMap %q git.user.name = %q, want octocat", configMap.Name, work.Git.User.Name)
		}
		if work.Git.User.Email != config.DefaultGitUserEmail {
			t.Errorf("work ConfigMap %q git.user.email = %q, want %q", configMap.Name, work.Git.User.Email, config.DefaultGitUserEmail)
		}
	}
}

func TestRenderResourcesRejectsEmptyGitIdentity(t *testing.T) {
	cfg := testConfig()
	cfg.Spec.Git = &config.Git{User: config.GitUser{Name: "   "}}

	_, err := RenderResources(cfg, testCluster())
	if err == nil {
		t.Fatal("RenderResources() error = nil, want an invalid Git identity")
	}
	if !strings.Contains(err.Error(), "spec.git.user.name") {
		t.Errorf("RenderResources() error = %v, want it to name spec.git.user.name", err)
	}
}
