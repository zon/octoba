package subjects

import (
	"reflect"
	"testing"
)

func TestUpdateSequences(t *testing.T) {
	previous := Sequences{
		"orders": {
			"orders.created": 40,
			"orders.shipped": 101,
		},
	}

	tests := []struct {
		name      string
		workflows map[string][]string
		next      uint64
		want      Sequences
	}{
		{
			name:      "unchanged patterns keep their sequence",
			workflows: map[string][]string{"orders": {"orders.shipped", "orders.created"}},
			next:      200,
			want: Sequences{
				"orders": {"orders.shipped": 101, "orders.created": 40},
			},
		},
		{
			name:      "new pattern starts at the next sequence",
			workflows: map[string][]string{"orders": {"orders.created", "orders.refunded"}},
			next:      150,
			want: Sequences{
				"orders": {"orders.created": 40, "orders.refunded": 150},
			},
		},
		{
			name:      "changed pattern starts at the next sequence",
			workflows: map[string][]string{"orders": {"orders.created", "orders.*"}},
			next:      150,
			want: Sequences{
				"orders": {"orders.created": 40, "orders.*": 150},
			},
		},
		{
			name:      "new workflow starts at the next sequence",
			workflows: map[string][]string{"billing": {"billing.created"}},
			next:      7,
			want: Sequences{
				"billing": {"billing.created": 7},
			},
		},
		{
			name:      "removed workflows are dropped",
			workflows: map[string][]string{},
			next:      7,
			want:      Sequences{},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := UpdateSequences(previous, tt.workflows, tt.next)
			if !reflect.DeepEqual(got, tt.want) {
				t.Errorf("UpdateSequences() = %v, want %v", got, tt.want)
			}
		})
	}
}

func TestTriggers(t *testing.T) {
	tests := []struct {
		name     string
		patterns map[string]uint64
		subject  string
		sequence uint64
		want     bool
	}{
		{
			name:     "before activation",
			patterns: map[string]uint64{"orders.created": 101},
			subject:  "orders.created",
			sequence: 100,
		},
		{
			name:     "at activation",
			patterns: map[string]uint64{"orders.created": 101},
			subject:  "orders.created",
			sequence: 101,
			want:     true,
		},
		{
			name:     "after activation",
			patterns: map[string]uint64{"orders.created": 101},
			subject:  "orders.created",
			sequence: 102,
			want:     true,
		},
		{
			name:     "different subject",
			patterns: map[string]uint64{"orders.created": 101},
			subject:  "orders.shipped",
			sequence: 102,
		},
		{
			name:     "another pattern is already active",
			patterns: map[string]uint64{"orders.*": 50, "orders.created": 101},
			subject:  "orders.created",
			sequence: 60,
			want:     true,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := Triggers(tt.patterns, tt.subject, tt.sequence); got != tt.want {
				t.Errorf("Triggers(%v, %q, %d) = %v, want %v", tt.patterns, tt.subject, tt.sequence, got, tt.want)
			}
		})
	}
}
