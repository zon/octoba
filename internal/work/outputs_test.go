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
