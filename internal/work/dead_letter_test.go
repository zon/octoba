package work

import "testing"

func TestScheduleDeadLetterMessageID(t *testing.T) {
	failure := DeadLetterFailure{
		Phase:     DeadLetterPhaseWork,
		Workflow:  "weekday-report",
		Namespace: "orders",
		Run:       "weekday-report-4k2p9",
		Schedule:  "0 9 * * 1-5",
	}
	base := deadLetterMessageID(failure, DeadLetterSource{})

	if got := deadLetterMessageID(failure, DeadLetterSource{}); got != base {
		t.Errorf("deadLetterMessageID() = %q, want the same id %q for a retry", got, base)
	}
	if got := deadLetterMessageID(failure, DeadLetterSource{Stream: "octoba", Epoch: "2026-12-02T12:00:00Z", Sequence: 42}); got != base {
		t.Errorf("deadLetterMessageID() with a source = %q, want the schedule id %q", got, base)
	}

	tests := []struct {
		name    string
		failure DeadLetterFailure
	}{
		{
			name:    "run name",
			failure: DeadLetterFailure{Phase: failure.Phase, Workflow: failure.Workflow, Namespace: failure.Namespace, Run: "weekday-report-5m3q8", Schedule: failure.Schedule},
		},
		{
			name:    "namespace",
			failure: DeadLetterFailure{Phase: failure.Phase, Workflow: failure.Workflow, Namespace: "billing", Run: failure.Run, Schedule: failure.Schedule},
		},
		{
			name:    "workflow name",
			failure: DeadLetterFailure{Phase: failure.Phase, Workflow: "weekday-archive", Namespace: failure.Namespace, Run: failure.Run, Schedule: failure.Schedule},
		},
		{
			name:    "phase",
			failure: DeadLetterFailure{Phase: "dispatch", Workflow: failure.Workflow, Namespace: failure.Namespace, Run: failure.Run, Schedule: failure.Schedule},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := deadLetterMessageID(tt.failure, DeadLetterSource{}); got == base {
				t.Errorf("deadLetterMessageID() = %q, want it to depend on %s", got, tt.name)
			}
		})
	}
}

func TestDeadLetterMessageID(t *testing.T) {
	failure := DeadLetterFailure{
		Phase:     DeadLetterPhaseWork,
		Workflow:  "orders-created",
		Namespace: "orders",
	}
	source := DeadLetterSource{Stream: "octoba", Epoch: "2026-12-02T12:00:00Z", Sequence: 42}
	base := deadLetterMessageID(failure, source)

	if got := deadLetterMessageID(failure, source); got != base {
		t.Errorf("deadLetterMessageID() = %q, want the same id %q", got, base)
	}

	tests := []struct {
		name    string
		failure DeadLetterFailure
		source  DeadLetterSource
	}{
		{
			name:    "stream",
			failure: failure,
			source:  DeadLetterSource{Stream: "other", Epoch: source.Epoch, Sequence: source.Sequence},
		},
		{
			name:    "epoch",
			failure: failure,
			source:  DeadLetterSource{Stream: source.Stream, Epoch: "2026-12-01T12:00:00Z", Sequence: source.Sequence},
		},
		{
			name:    "sequence",
			failure: failure,
			source:  DeadLetterSource{Stream: source.Stream, Epoch: source.Epoch, Sequence: 43},
		},
		{
			name:    "namespace",
			failure: DeadLetterFailure{Phase: failure.Phase, Workflow: failure.Workflow, Namespace: "billing"},
			source:  source,
		},
		{
			name:    "workflow name",
			failure: DeadLetterFailure{Phase: failure.Phase, Workflow: "orders-updated", Namespace: failure.Namespace},
			source:  source,
		},
		{
			name:    "phase",
			failure: DeadLetterFailure{Phase: "dispatch", Workflow: failure.Workflow, Namespace: failure.Namespace},
			source:  source,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := deadLetterMessageID(tt.failure, tt.source); got == base {
				t.Errorf("deadLetterMessageID() = %q, want it to depend on %s", got, tt.name)
			}
		})
	}
}
