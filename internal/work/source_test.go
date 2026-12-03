package work

import (
	"encoding/json"
	"errors"
	"path/filepath"
	"testing"
	"time"

	"github.com/nats-io/nats.go"
)

func TestBuildPlanWritesMessageInputs(t *testing.T) {
	created := time.Date(2026, 12, 2, 12, 0, 0, 0, time.UTC)
	source := Source{
		Stream:   "octoba",
		Epoch:    created.Format(time.RFC3339),
		Subject:  "orders.created",
		Sequence: 42,
		Headers: nats.Header{
			"Content-Type": {"application/json"},
			"Nats-Msg-Id":  {"abc"},
			"Tenant":       {"acme", "backup"},
		},
		Body:    []byte(`{"order":123}`),
		Created: created,
	}
	args := Args{Stream: "octoba", Epoch: source.Epoch, Sequence: 42, Subject: source.Subject}

	plan, err := BuildPlan(args, Config{}, Settings{}, source, "/inputs")
	if err != nil {
		t.Fatalf("BuildPlan() error = %v", err)
	}
	if len(plan.Inputs) != 2 {
		t.Fatalf("Inputs = %+v, want body and headers", plan.Inputs)
	}

	body := plan.Inputs[0]
	if body.Path != filepath.Join("/inputs", "body.json") {
		t.Errorf("body path = %q", body.Path)
	}
	if string(body.Data) != `{"order":123}` {
		t.Errorf("body = %q", body.Data)
	}

	headers := plan.Inputs[1]
	if headers.Path != filepath.Join("/inputs", "headers.json") {
		t.Errorf("headers path = %q", headers.Path)
	}
	var decoded map[string][]string
	if err := json.Unmarshal(headers.Data, &decoded); err != nil {
		t.Fatalf("decode headers JSON: %v\n%s", err, headers.Data)
	}
	if len(decoded) != 2 {
		t.Errorf("headers = %v, want Content-Type and Tenant only", decoded)
	}
	if _, ok := decoded["Nats-Msg-Id"]; ok {
		t.Errorf("headers = %v, want NATS headers omitted", decoded)
	}
	if len(decoded["Tenant"]) != 2 || decoded["Tenant"][0] != "acme" {
		t.Errorf("Tenant = %v, want [acme backup]", decoded["Tenant"])
	}
	if len(decoded["Content-Type"]) != 1 || decoded["Content-Type"][0] != "application/json" {
		t.Errorf("Content-Type = %v", decoded["Content-Type"])
	}
}

func TestBuildPlanRejectsEpochMismatch(t *testing.T) {
	source := Source{
		Stream:   "octoba",
		Headers:  nats.Header{},
		Body:     []byte(`{}`),
		Created:  time.Date(2026, 12, 2, 12, 0, 0, 0, time.UTC),
		Sequence: 42,
	}
	args := Args{
		Stream:   "octoba",
		Epoch:    "2026-12-01T09:00:00Z",
		Sequence: 42,
	}

	_, err := BuildPlan(args, Config{}, Settings{}, source, "/inputs")
	if err == nil {
		t.Fatal("BuildPlan() error = nil, want an epoch mismatch")
	}
	var failure *InputFailure
	if !errors.As(err, &failure) {
		t.Fatalf("BuildPlan() error = %T, want *InputFailure", err)
	}
	if failure.ExitCode() != 3 {
		t.Errorf("ExitCode() = %d, want 3", failure.ExitCode())
	}
}

func TestSameStreamEpoch(t *testing.T) {
	created := time.Date(2026, 12, 2, 12, 0, 0, 0, time.UTC)

	tests := []struct {
		name     string
		recorded string
		created  time.Time
		want     bool
	}{
		{
			name:     "matches",
			recorded: "2026-12-02T12:00:00Z",
			created:  created,
			want:     true,
		},
		{
			name:     "matches another timezone",
			recorded: "2026-12-02T13:00:00+01:00",
			created:  created,
			want:     true,
		},
		{
			name:     "different",
			recorded: "2026-12-01T12:00:00Z",
			created:  created,
			want:     false,
		},
		{
			name:     "invalid",
			recorded: "yesterday",
			created:  created,
			want:     false,
		},
		{
			name:     "empty",
			recorded: "",
			created:  created,
			want:     false,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := sameStreamEpoch(tt.recorded, tt.created); got != tt.want {
				t.Errorf("sameStreamEpoch(%q, %v) = %t, want %t", tt.recorded, tt.created, got, tt.want)
			}
		})
	}
}
