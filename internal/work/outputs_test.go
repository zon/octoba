package work

import "testing"

func TestOutputMessageID(t *testing.T) {
	source := Source{Stream: "octoba", Epoch: "2026-12-02T12:00:00Z", Sequence: 42}
	args := Args{Namespace: "orders", Name: "orders-created"}
	subject := "review.created"
	base := outputMessageID(source, args, subject)

	if got := outputMessageID(source, args, subject); got != base {
		t.Errorf("outputMessageID() = %q, want the same id %q", got, base)
	}
	if got := outputMessageID(Source{}, Args{
		Stream:    source.Stream,
		Epoch:     source.Epoch,
		Sequence:  source.Sequence,
		Namespace: args.Namespace,
		Name:      args.Name,
	}, subject); got != base {
		t.Errorf("outputMessageID() from args = %q, want the source id %q", got, base)
	}

	tests := []struct {
		name   string
		source Source
		args   Args
		value  string
	}{
		{
			name:   "stream",
			source: Source{Stream: "other", Epoch: source.Epoch, Sequence: source.Sequence},
			args:   args,
			value:  subject,
		},
		{
			name:   "epoch",
			source: Source{Stream: source.Stream, Epoch: "2026-12-01T12:00:00Z", Sequence: source.Sequence},
			args:   args,
			value:  subject,
		},
		{
			name:   "sequence",
			source: Source{Stream: source.Stream, Epoch: source.Epoch, Sequence: 43},
			args:   args,
			value:  subject,
		},
		{
			name:   "namespace",
			source: source,
			args:   Args{Namespace: "billing", Name: args.Name},
			value:  subject,
		},
		{
			name:   "workflow name",
			source: source,
			args:   Args{Namespace: args.Namespace, Name: "orders-updated"},
			value:  subject,
		},
		{
			name:   "output subject",
			source: source,
			args:   args,
			value:  "review.updated",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := outputMessageID(tt.source, tt.args, tt.value); got == base {
				t.Errorf("outputMessageID() = %q, want it to depend on %s", got, tt.name)
			}
		})
	}
}

func TestOutputMessageIDDiffersFromDeadLetterMessageID(t *testing.T) {
	source := Source{Stream: "octoba", Epoch: "2026-12-02T12:00:00Z", Sequence: 42}
	args := Args{Namespace: "orders", Name: "orders-created"}
	runArgs := Args{Run: "weekday-report-4k2p9", Namespace: "orders", Name: "weekday-report"}

	tests := []struct {
		name     string
		source   Source
		args     Args
		phase    string
		dlSource DeadLetterSource
	}{
		{
			name:     "source work",
			source:   source,
			args:     args,
			phase:    DeadLetterPhaseWork,
			dlSource: DeadLetterSource{Stream: source.Stream, Epoch: source.Epoch, Sequence: source.Sequence},
		},
		{
			name:     "source dispatch",
			source:   source,
			args:     args,
			phase:    "dispatch",
			dlSource: DeadLetterSource{Stream: source.Stream, Epoch: source.Epoch, Sequence: source.Sequence},
		},
		{
			name:  "schedule work",
			args:  runArgs,
			phase: DeadLetterPhaseWork,
		},
		{
			name:  "schedule dispatch",
			args:  runArgs,
			phase: "dispatch",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			failure := DeadLetterFailure{
				Phase:     tt.phase,
				Workflow:  tt.args.Name,
				Namespace: tt.args.Namespace,
				Run:       tt.args.Run,
			}
			outputID := outputMessageID(tt.source, tt.args, tt.phase)
			deadLetterID := deadLetterMessageID(failure, tt.dlSource)
			if outputID == deadLetterID {
				t.Errorf("output and dead-letter ids both = %q, want distinct ids", outputID)
			}
		})
	}
}

func TestScheduleOutputMessageID(t *testing.T) {
	args := Args{
		Run:       "weekday-report-4k2p9",
		Namespace: "orders",
		Name:      "weekday-report",
	}
	subject := "review.created"
	base := outputMessageID(Source{}, args, subject)

	if got := outputMessageID(Source{}, args, subject); got != base {
		t.Errorf("outputMessageID() = %q, want the same id %q for a retry", got, base)
	}
	if got := outputMessageID(Source{Stream: "octoba", Epoch: "2026-12-02T12:00:00Z", Sequence: 42}, args, subject); got != base {
		t.Errorf("outputMessageID() with a source = %q, want the schedule id %q", got, base)
	}

	later := args
	later.Run = "weekday-report-5m3q8"
	if got := outputMessageID(Source{}, later, subject); got == base {
		t.Errorf("outputMessageID() = %q, want a later run to publish again", got)
	}

	tests := []struct {
		name  string
		args  Args
		value string
	}{
		{
			name:  "run name",
			args:  Args{Run: "weekday-report-5m3q8", Namespace: args.Namespace, Name: args.Name},
			value: subject,
		},
		{
			name:  "namespace",
			args:  Args{Run: args.Run, Namespace: "billing", Name: args.Name},
			value: subject,
		},
		{
			name:  "workflow name",
			args:  Args{Run: args.Run, Namespace: args.Namespace, Name: "weekday-archive"},
			value: subject,
		},
		{
			name:  "output subject",
			args:  args,
			value: "review.updated",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := outputMessageID(Source{}, tt.args, tt.value); got == base {
				t.Errorf("outputMessageID() = %q, want it to depend on %s", got, tt.name)
			}
		})
	}
}
