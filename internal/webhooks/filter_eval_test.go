package webhooks

import (
	"encoding/json"
	"testing"
)

func TestMatchesFilterProperties(t *testing.T) {
	tests := []struct {
		name   string
		filter Filter
		body   string
		want   bool
	}{
		{
			name:   "nested path",
			filter: Filter{Path: "pull_request.base.ref", Values: []string{"refs/heads/main"}},
			body:   `{"pull_request":{"base":{"ref":"refs/heads/main"}}}`,
			want:   true,
		},
		{
			name:   "several values",
			filter: Filter{Path: "action", Values: []string{"opened", "reopened"}},
			body:   `{"action":"reopened"}`,
			want:   true,
		},
		{
			name:   "missing property",
			filter: Filter{Path: "ref", Values: []string{"refs/heads/main"}},
			body:   `{"repository":{"name":"octoba"}}`,
			want:   false,
		},
		{
			name:   "missing nested property",
			filter: Filter{Path: "sender.login", Values: []string{"zon"}},
			body:   `{"sender":{"name":"zon"}}`,
			want:   false,
		},
		{
			name:   "non-string property",
			filter: Filter{Path: "draft", Values: []string{"false"}},
			body:   `{"draft":false}`,
			want:   false,
		},
		{
			name:   "array path",
			filter: Filter{Path: "commits.id", Values: []string{"abc123"}},
			body:   `{"commits":[{"id":"abc123"}]}`,
			want:   false,
		},
		{
			name:   "array index path",
			filter: Filter{Path: "commits.0.id", Values: []string{"abc123"}},
			body:   `{"commits":[{"id":"abc123"}]}`,
			want:   false,
		},
		{
			name:   "case differences",
			filter: Filter{Path: "ref", Values: []string{"refs/heads/main"}},
			body:   `{"ref":"refs/heads/Main"}`,
			want:   false,
		},
		{
			name:   "value not in list",
			filter: Filter{Path: "ref", Values: []string{"refs/heads/main", "refs/heads/release"}},
			body:   `{"ref":"refs/heads/other"}`,
			want:   false,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var payload any
			if err := json.Unmarshal([]byte(tt.body), &payload); err != nil {
				t.Fatalf("parse body: %v", err)
			}

			if got := matchesFilter(tt.filter, payload); got != tt.want {
				t.Errorf("matchesFilter() = %t, want %t", got, tt.want)
			}
		})
	}
}

func TestMatchesFiltersConditions(t *testing.T) {
	tests := []struct {
		name    string
		filters Filters
		body    string
		want    bool
	}{
		{
			name: "empty filters",
			body: `{"ref":"refs/heads/other"}`,
			want: true,
		},
		{
			name:    "empty lists",
			filters: Filters{Require: []Filter{}, Reject: []Filter{}},
			body:    `{"ref":"refs/heads/other"}`,
			want:    true,
		},
		{
			name: "matching require",
			filters: Filters{
				Require: []Filter{{Path: "ref", Values: []string{"refs/heads/main"}}},
			},
			body: `{"ref":"refs/heads/main"}`,
			want: true,
		},
		{
			name: "non-matching require",
			filters: Filters{
				Require: []Filter{{Path: "ref", Values: []string{"refs/heads/main"}}},
			},
			body: `{"ref":"refs/heads/other"}`,
			want: false,
		},
		{
			name: "matching reject",
			filters: Filters{
				Reject: []Filter{{Path: "sender.login", Values: []string{"dependabot[bot]"}}},
			},
			body: `{"sender":{"login":"dependabot[bot]"}}`,
			want: false,
		},
		{
			name: "non-matching reject",
			filters: Filters{
				Reject: []Filter{{Path: "sender.login", Values: []string{"dependabot[bot]"}}},
			},
			body: `{"sender":{"login":"zon"}}`,
			want: true,
		},
		{
			name: "every require must match",
			filters: Filters{
				Require: []Filter{
					{Path: "ref", Values: []string{"refs/heads/main"}},
					{Path: "action", Values: []string{"opened"}},
				},
			},
			body: `{"ref":"refs/heads/main","action":"closed"}`,
			want: false,
		},
		{
			name: "every require matches",
			filters: Filters{
				Require: []Filter{
					{Path: "ref", Values: []string{"refs/heads/main"}},
					{Path: "action", Values: []string{"opened"}},
				},
			},
			body: `{"ref":"refs/heads/main","action":"opened"}`,
			want: true,
		},
		{
			name: "missing require property",
			filters: Filters{
				Require: []Filter{{Path: "draft", Values: []string{"false"}}},
			},
			body: `{"ref":"refs/heads/main"}`,
			want: false,
		},
		{
			name: "missing reject property",
			filters: Filters{
				Reject: []Filter{{Path: "draft", Values: []string{"true"}}},
			},
			body: `{"ref":"refs/heads/main"}`,
			want: true,
		},
		{
			name: "non-string reject property",
			filters: Filters{
				Reject: []Filter{{Path: "draft", Values: []string{"false"}}},
			},
			body: `{"draft":false}`,
			want: true,
		},
		{
			name: "case-sensitive require",
			filters: Filters{
				Require: []Filter{{Path: "ref", Values: []string{"refs/heads/main"}}},
			},
			body: `{"ref":"refs/heads/Main"}`,
			want: false,
		},
		{
			name: "invalid JSON",
			filters: Filters{
				Require: []Filter{{Path: "ref", Values: []string{"refs/heads/main"}}},
			},
			body: `{"ref":`,
			want: false,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := matchesFilters(tt.filters, []byte(tt.body)); got != tt.want {
				t.Errorf("matchesFilters() = %t, want %t", got, tt.want)
			}
		})
	}
}
