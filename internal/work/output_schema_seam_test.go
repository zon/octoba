//go:build seam

package work

import (
	"context"
	"strings"
	"testing"

	"github.com/zon/octoba/internal/config"
)

func TestExecuteValidatesOutputSchema(t *testing.T) {
	order := map[string]any{
		"type":     "object",
		"required": []any{"id"},
		"properties": map[string]any{
			"id": map[string]any{"type": "string"},
		},
	}
	tests := []struct {
		name        string
		output      config.Output
		file        []byte
		wantPublish bool
	}{
		{
			name:        "output file",
			output:      config.Output{Subject: "review.created", Schema: "order"},
			file:        []byte(`{"id":"123"}`),
			wantPublish: true,
		},
		{
			name:        "default",
			output:      config.Output{Subject: "review.created", Schema: "order", Default: `{"id":"123"}`},
			wantPublish: true,
		},
		{
			name:   "output file mismatch",
			output: config.Output{Subject: "review.created", Schema: "order"},
			file:   []byte(`{"id":123}`),
		},
		{
			name:   "default mismatch",
			output: config.Output{Subject: "review.created", Schema: "order", Default: `{"id":123}`},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			files := newFakeFilesystem()
			runner := &fakeRunner{run: func(context.Context, Command) error {
				if tt.file != nil {
					files.files[tt.output.FilePath()] = tt.file
				}
				return nil
			}}
			publisher := &fakePublisher{}
			plan := &Plan{
				Args: Args{Namespace: "orders", Name: "orders-created"},
				Config: Config{
					Command: []string{"run"},
					Schemas: map[string]map[string]any{"order": order},
					Out:     []config.Output{tt.output},
				},
			}

			err := (&Executor{
				Filesystem: files,
				Runner:     runner,
				Publisher:  publisher,
			}).Execute(context.Background(), plan)
			if tt.wantPublish {
				if err != nil {
					t.Fatalf("Execute() error = %v", err)
				}
				if publisher.publishes != 1 {
					t.Errorf("publish calls = %d, want 1", publisher.publishes)
				}
				if len(plan.Outputs) != 1 {
					t.Errorf("outputs = %#v, want the published output", plan.Outputs)
				}
				return
			}

			if err == nil {
				t.Fatal("Execute() error = nil, want an output schema failure")
			}
			if code := ExitCode(err); code != 1 {
				t.Errorf("ExitCode() = %d, want 1", code)
			}
			for _, text := range []string{"orders-created", "review.created", "order", "/id"} {
				if !strings.Contains(err.Error(), text) {
					t.Errorf("error = %q, want it to contain %q", err, text)
				}
			}
			if publisher.publishes != 0 {
				t.Errorf("publish calls = %d, want none", publisher.publishes)
			}
			if len(plan.Outputs) != 0 {
				t.Errorf("outputs = %#v, want none", plan.Outputs)
			}
		})
	}
}

func TestExecuteValidatesOutputSchemaNumberPrecision(t *testing.T) {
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
			output := config.Output{Subject: "review.created", Schema: "order"}
			files := newFakeFilesystem()
			files.files[output.FilePath()] = []byte(tt.body)
			publisher := &fakePublisher{}
			plan := &Plan{
				Args: Args{Namespace: "orders", Name: "orders-created"},
				Config: Config{
					Command: []string{"run"},
					Schemas: map[string]map[string]any{"order": tt.document},
					Out:     []config.Output{output},
				},
			}

			err := (&Executor{
				Filesystem: files,
				Runner:     &fakeRunner{},
				Publisher:  publisher,
			}).Execute(context.Background(), plan)
			if tt.want {
				if err != nil {
					t.Fatalf("Execute() error = %v", err)
				}
				if publisher.publishes != 1 {
					t.Errorf("publish calls = %d, want 1", publisher.publishes)
				}
				return
			}
			if err == nil {
				t.Fatal("Execute() error = nil, want an output schema failure")
			}
			if publisher.publishes != 0 {
				t.Errorf("publish calls = %d, want none", publisher.publishes)
			}
		})
	}
}

func TestExecuteRejectsOutputSchemaTrailingData(t *testing.T) {
	output := config.Output{Subject: "review.created", Schema: "order"}
	files := newFakeFilesystem()
	files.files[output.FilePath()] = []byte(`{"id":"123"} {"id":"456"}`)
	publisher := &fakePublisher{}
	plan := &Plan{
		Args: Args{Namespace: "orders", Name: "orders-created"},
		Config: Config{
			Command: []string{"run"},
			Schemas: map[string]map[string]any{
				"order": {
					"type":     "object",
					"required": []any{"id"},
					"properties": map[string]any{
						"id": map[string]any{"type": "string"},
					},
				},
			},
			Out: []config.Output{output},
		},
	}

	err := (&Executor{
		Filesystem: files,
		Runner:     &fakeRunner{},
		Publisher:  publisher,
	}).Execute(context.Background(), plan)
	if err == nil {
		t.Fatal("Execute() error = nil, want a trailing data failure")
	}
	if !strings.Contains(err.Error(), "not valid JSON") {
		t.Errorf("error = %q, want it to report invalid JSON", err)
	}
	if publisher.publishes != 0 {
		t.Errorf("publish calls = %d, want none", publisher.publishes)
	}
}

func TestExecuteScheduleValidatesOutputSchema(t *testing.T) {
	output := config.Output{Subject: "review.created", Schema: "order"}
	files := newFakeFilesystem()
	files.files[output.FilePath()] = []byte(`{"id":123}`)
	publisher := &fakePublisher{}
	plan := &Plan{
		Args: Args{
			Run:       "weekday-report-4k2p9",
			Namespace: "orders",
			Name:      "weekday-report",
		},
		Config: Config{
			Cron:    "0 9 * * 1-5",
			Command: []string{"run"},
			Schemas: map[string]map[string]any{
				"order": {
					"type":     "object",
					"required": []any{"id"},
					"properties": map[string]any{
						"id": map[string]any{"type": "string"},
					},
				},
			},
			Out: []config.Output{output},
		},
	}

	err := (&Executor{
		Filesystem: files,
		Runner:     &fakeRunner{},
		Publisher:  publisher,
	}).Execute(context.Background(), plan)
	if err == nil {
		t.Fatal("Execute() error = nil, want an output schema failure")
	}
	if code := ExitCode(err); code != 1 {
		t.Errorf("ExitCode() = %d, want 1", code)
	}
	for _, text := range []string{"weekday-report", "review.created", "order", "/id"} {
		if !strings.Contains(err.Error(), text) {
			t.Errorf("error = %q, want it to contain %q", err, text)
		}
	}
	if publisher.publishes != 0 {
		t.Errorf("publish calls = %d, want none", publisher.publishes)
	}
	if len(plan.Outputs) != 0 {
		t.Errorf("outputs = %#v, want none", plan.Outputs)
	}
}

func TestExecuteRejectsOutputWithMissingSchemaDocument(t *testing.T) {
	output := config.Output{Subject: "review.created", Schema: "absent"}
	files := newFakeFilesystem()
	files.files[output.FilePath()] = []byte(`{"id":"123"}`)
	publisher := &fakePublisher{}
	plan := &Plan{
		Args: Args{Namespace: "orders", Name: "orders-created"},
		Config: Config{
			Command: []string{"run"},
			Out:     []config.Output{output},
		},
	}

	err := (&Executor{
		Filesystem: files,
		Runner:     &fakeRunner{},
		Publisher:  publisher,
	}).Execute(context.Background(), plan)
	if err == nil {
		t.Fatal("Execute() error = nil, want a missing schema failure")
	}
	if code := ExitCode(err); code != 1 {
		t.Errorf("ExitCode() = %d, want 1", code)
	}
	for _, text := range []string{"orders-created", "review.created", "absent"} {
		if !strings.Contains(err.Error(), text) {
			t.Errorf("error = %q, want it to contain %q", err, text)
		}
	}
	if publisher.publishes != 0 {
		t.Errorf("publish calls = %d, want none", publisher.publishes)
	}
	if len(plan.Outputs) != 0 {
		t.Errorf("outputs = %#v, want none", plan.Outputs)
	}
}
