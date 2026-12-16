package work

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/nats-io/nats.go"
	"github.com/zon/octoba/internal/config"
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

func TestBuildPlanValidatesInputSchema(t *testing.T) {
	created := time.Date(2026, 12, 2, 12, 0, 0, 0, time.UTC)
	order := map[string]any{
		"type":     "object",
		"required": []any{"id"},
		"properties": map[string]any{
			"id": map[string]any{"type": "string"},
		},
	}
	work := Config{
		Input:   &config.Input{Schema: "order"},
		Schemas: map[string]map[string]any{"order": order},
	}

	tests := []struct {
		name string
		body string
		want string
	}{
		{name: "valid body", body: `{"id":"123"}`},
		{
			name: "missing property",
			body: `{"other":true}`,
			want: "missing property 'id'",
		},
		{
			name: "wrong type",
			body: `{"id":123}`,
			want: "/id",
		},
		{
			name: "invalid JSON",
			body: `not json`,
			want: "not valid JSON",
		},
		{
			name: "trailing data",
			body: `{"id":"123"} {"id":"456"}`,
			want: "not valid JSON",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			source := Source{
				Stream:   "octoba",
				Epoch:    created.Format(time.RFC3339),
				Subject:  "orders.created",
				Sequence: 42,
				Headers:  nats.Header{"Tenant": {"acme"}},
				Body:     []byte(tt.body),
				Created:  created,
			}
			args := Args{
				Stream:   "octoba",
				Epoch:    source.Epoch,
				Sequence: 42,
				Subject:  source.Subject,
				Name:     "orders-created",
			}

			plan, err := BuildPlan(args, work, Settings{}, source, "/inputs")
			if tt.want == "" {
				if err != nil {
					t.Fatalf("BuildPlan() error = %v", err)
				}
				if len(plan.Inputs) != 2 {
					t.Errorf("Inputs = %+v, want body and headers", plan.Inputs)
				}
				return
			}

			if err == nil {
				t.Fatalf("BuildPlan() error = nil, want %q", tt.want)
			}
			var failure *InputFailure
			if !errors.As(err, &failure) {
				t.Fatalf("BuildPlan() error = %T, want *InputFailure", err)
			}
			if failure.ExitCode() != 3 {
				t.Errorf("ExitCode() = %d, want 3", failure.ExitCode())
			}
			for _, text := range []string{"orders-created", "orders.created", "order", tt.want} {
				if !strings.Contains(err.Error(), text) {
					t.Errorf("error = %q, want it to contain %q", err, text)
				}
			}
		})
	}
}

func TestBuildPlanValidatesInputSchemaNumberPrecision(t *testing.T) {
	created := time.Date(2026, 12, 2, 12, 0, 0, 0, time.UTC)
	tests := []struct {
		name     string
		document map[string]any
		body     string
		want     bool
	}{
		{
			name:     "maximum",
			document: map[string]any{"type": "integer", "maximum": int64(9007199254740992)},
			body:     `9007199254740993`,
			want:     false,
		},
		{
			name:     "const",
			document: map[string]any{"const": int64(9007199254740992)},
			body:     `9007199254740993`,
			want:     false,
		},
		{
			name:     "matching maximum",
			document: map[string]any{"type": "integer", "maximum": int64(9007199254740992)},
			body:     `9007199254740992`,
			want:     true,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			source := Source{
				Stream:   "octoba",
				Epoch:    created.Format(time.RFC3339),
				Subject:  "orders.created",
				Sequence: 42,
				Body:     []byte(tt.body),
				Created:  created,
			}
			args := Args{
				Stream:   "octoba",
				Epoch:    source.Epoch,
				Sequence: 42,
				Subject:  source.Subject,
				Name:     "orders-created",
			}
			work := Config{
				Input:   &config.Input{Schema: "order"},
				Schemas: map[string]map[string]any{"order": tt.document},
			}

			_, err := BuildPlan(args, work, Settings{}, source, "/inputs")
			if tt.want {
				if err != nil {
					t.Fatalf("BuildPlan() error = %v", err)
				}
				return
			}
			if err == nil {
				t.Fatal("BuildPlan() error = nil, want a schema failure")
			}
			if !InputExitCode(err) {
				t.Errorf("BuildPlan() error = %v, want an input failure", err)
			}
		})
	}
}

func TestBuildPlanSkipsInputSchemaWithoutReference(t *testing.T) {
	created := time.Date(2026, 12, 2, 12, 0, 0, 0, time.UTC)
	source := Source{
		Stream:  "octoba",
		Epoch:   created.Format(time.RFC3339),
		Subject: "orders.created",
		Body:    []byte(`{"id":123}`),
		Created: created,
	}
	args := Args{Stream: "octoba", Epoch: source.Epoch, Sequence: 42, Subject: source.Subject}
	work := Config{
		Schemas: map[string]map[string]any{
			"order": {"type": "object", "properties": map[string]any{"id": map[string]any{"type": "string"}}},
		},
	}

	plan, err := BuildPlan(args, work, Settings{}, source, "/inputs")
	if err != nil {
		t.Fatalf("BuildPlan() error = %v", err)
	}
	if len(plan.Inputs) != 2 {
		t.Errorf("Inputs = %+v, want body and headers", plan.Inputs)
	}
}

func TestBuildPlanChecksOnlyInputBody(t *testing.T) {
	created := time.Date(2026, 12, 2, 12, 0, 0, 0, time.UTC)
	source := Source{
		Stream:   "octoba",
		Epoch:    created.Format(time.RFC3339),
		Subject:  "not-the-body",
		Sequence: 42,
		Headers:  nats.Header{"Content-Type": {"text/plain"}},
		Body:     []byte(`{"id":"123"}`),
		Created:  created,
	}
	args := Args{Stream: "octoba", Epoch: source.Epoch, Sequence: 42, Subject: source.Subject}
	work := Config{
		Input: &config.Input{Schema: "order"},
		Schemas: map[string]map[string]any{
			"order": {
				"type":                 "object",
				"required":             []any{"id"},
				"additionalProperties": false,
				"properties": map[string]any{
					"id": map[string]any{"type": "string"},
				},
			},
		},
	}

	if _, err := BuildPlan(args, work, Settings{}, source, "/inputs"); err != nil {
		t.Fatalf("BuildPlan() error = %v, want only the body to be checked", err)
	}
}

func TestBuildPlanScheduleSkipsInputSchema(t *testing.T) {
	args := Args{Run: "weekday-report-4k2p9", Name: "weekday-report"}
	work := Config{
		Cron:  "0 9 * * 1-5",
		Input: &config.Input{Schema: "order"},
		Schemas: map[string]map[string]any{
			"order": {"type": "object", "required": []any{"id"}},
		},
	}

	plan, err := BuildPlan(args, work, Settings{}, Source{Body: []byte(`{}`)}, "/inputs")
	if err != nil {
		t.Fatalf("BuildPlan() error = %v", err)
	}
	if len(plan.Inputs) != 0 {
		t.Errorf("Inputs = %+v, want none", plan.Inputs)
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

func TestNATSUnavailable(t *testing.T) {
	tests := []struct {
		name string
		err  error
		want bool
	}{
		{name: "connection closed", err: nats.ErrConnectionClosed, want: true},
		{name: "wrapped timeout", err: fmt.Errorf("fetch: %w", nats.ErrTimeout), want: true},
		{name: "reconnecting", err: nats.ErrConnectionReconnecting, want: true},
		{name: "no responders", err: nats.ErrNoResponders, want: true},
		{name: "no stream response", err: nats.ErrNoStreamResponse, want: true},
		{name: "deadline", err: context.DeadlineExceeded, want: true},
		{name: "canceled", err: context.Canceled, want: true},
		{
			name: "server unavailable",
			err:  &nats.APIError{Code: 503, Description: "unavailable"},
			want: true,
		},
		{name: "message not found", err: nats.ErrMsgNotFound, want: false},
		{name: "stream not found", err: nats.ErrStreamNotFound, want: false},
		{name: "other failure", err: errors.New("boom"), want: false},
		{name: "nil", err: nil, want: false},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := natsUnavailable(tt.err); got != tt.want {
				t.Errorf("natsUnavailable(%v) = %t, want %t", tt.err, got, tt.want)
			}
		})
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
