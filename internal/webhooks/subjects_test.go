package webhooks

import (
	"reflect"
	"testing"
)

func TestStreamSubjects(t *testing.T) {
	tests := []struct {
		name   string
		config *Config
		want   []string
	}{
		{
			name: "push",
			config: &Config{Repos: []Repo{
				{URI: "github.com/zon/octoba", Events: []string{"push"}},
			}},
			want: []string{"github.zon/octoba.push"},
		},
		{
			name: "nested repo path",
			config: &Config{Repos: []Repo{
				{URI: "gitlab.com/group/subgroup/project", Events: []string{"push"}},
			}},
			want: []string{"github.group/subgroup/project.push"},
		},
		{
			name: "several events",
			config: &Config{Repos: []Repo{
				{URI: "github.com/zon/octoba", Events: []string{"push", "issues"}},
			}},
			want: []string{
				"github.zon/octoba.issues",
				"github.zon/octoba.push",
			},
		},
		{
			name: "empty event list",
			config: &Config{Repos: []Repo{
				{URI: "github.com/zon/octoba", Events: []string{}},
			}},
			want: []string{"github.zon/octoba.>"},
		},
		{
			name: "omitted event list",
			config: &Config{Repos: []Repo{
				{URI: "github.com/zon/octoba"},
			}},
			want: []string{"github.zon/octoba.>"},
		},
		{
			name: "dotted path with event",
			config: &Config{Repos: []Repo{
				{URI: "github.com/zon/v1.0", Events: []string{"push"}},
			}},
			want: []string{"github.zon/v1%2E0.push"},
		},
		{
			name: "dotted path with wildcard",
			config: &Config{Repos: []Repo{
				{URI: "github.com/zon/v1.0"},
			}},
			want: []string{"github.zon/v1%2E0.>"},
		},
		{
			name: "duplicate subjects across repos",
			config: &Config{Repos: []Repo{
				{URI: "github.com/zon/octoba", Events: []string{"push"}},
				{URI: "gitlab.com/zon/octoba", Events: []string{"push", "issues"}},
			}},
			want: []string{
				"github.zon/octoba.issues",
				"github.zon/octoba.push",
			},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := tt.config.StreamSubjects(); !reflect.DeepEqual(got, tt.want) {
				t.Errorf("StreamSubjects() = %v, want %v", got, tt.want)
			}
		})
	}
}

func TestStreamSubjectsWithoutConfig(t *testing.T) {
	var config *Config
	if got := config.StreamSubjects(); got != nil {
		t.Errorf("StreamSubjects() = %v, want nil", got)
	}
}
