//go:build seam

package work

import (
	"context"
	"testing"

	"github.com/zon/octoba/internal/config"
)

func TestExecuteReadsOutputs(t *testing.T) {
	tests := []struct {
		name      string
		output    config.Output
		file      []byte
		wantData  string
		wantCount int
		wantErr   bool
	}{
		{
			name:      "output file",
			output:    config.Output{Subject: "review.created"},
			file:      []byte(`{"review":"file"}`),
			wantData:  `{"review":"file"}`,
			wantCount: 1,
		},
		{
			name:      "default",
			output:    config.Output{Subject: "review.created", Default: `{"review":"default"}`},
			wantData:  `{"review":"default"}`,
			wantCount: 1,
		},
		{
			name:    "missing file without a default",
			output:  config.Output{Subject: "review.created"},
			wantErr: true,
		},
		{
			name:      "empty output",
			output:    config.Output{Subject: "review.created"},
			file:      []byte(" \n\t"),
			wantCount: 0,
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
			plan := &Plan{
				Config: Config{
					Command: []string{"run"},
					Out:     []config.Output{tt.output},
				},
			}
			publisher := &fakePublisher{}

			err := (&Executor{Filesystem: files, Runner: runner, Publisher: publisher}).Execute(context.Background(), plan)
			if tt.wantErr {
				if err == nil {
					t.Fatal("Execute() error = nil, want a missing output failure")
				}
				if code := ExitCode(err); code != 1 {
					t.Errorf("ExitCode() = %d, want 1", code)
				}
				return
			}
			if err != nil {
				t.Fatalf("Execute() error = %v", err)
			}

			if len(plan.Outputs) != tt.wantCount {
				t.Fatalf("outputs = %#v, want %d", plan.Outputs, tt.wantCount)
			}
			if tt.wantCount == 0 {
				return
			}
			if plan.Outputs[0].Subject != tt.output.Subject {
				t.Errorf("output subject = %q, want %q", plan.Outputs[0].Subject, tt.output.Subject)
			}
			if string(plan.Outputs[0].Data) != tt.wantData {
				t.Errorf("output data = %q, want %q", plan.Outputs[0].Data, tt.wantData)
			}
		})
	}
}

func TestExecuteDoesNotReadOutputsAfterCommandFailure(t *testing.T) {
	files := newFakeFilesystem()
	plan := &Plan{
		Config: Config{
			Command: []string{"run"},
			Out:     []config.Output{{Subject: "review.created"}},
		},
	}
	files.files["/outputs/review-created.json"] = []byte(`{"review":"file"}`)

	err := (&Executor{
		Filesystem: files,
		Runner:     &fakeRunner{err: &CommandFailure{Code: 7}},
	}).Execute(context.Background(), plan)
	if err == nil {
		t.Fatal("Execute() error = nil, want a command failure")
	}
	if len(plan.Outputs) != 0 {
		t.Errorf("outputs = %#v, want none after a command failure", plan.Outputs)
	}
}
