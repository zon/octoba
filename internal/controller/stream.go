package controller

import (
	"context"
	"sort"
	"time"

	"github.com/nats-io/nats.go"
	"github.com/zon/octoba/internal/apply"
	"github.com/zon/octoba/internal/subjects"
)

// ReasonStreamRejectedSubject reports that the stream rejected a subject or pattern.
const ReasonStreamRejectedSubject = "StreamRejectedSubject"

// ConfigStreamSubjects returns every subject one config needs on the stream:
// trigger patterns and the output and dead-letter subjects of every trigger and
// schedule. It returns them once each in sorted order.
func ConfigStreamSubjects(cfg *apply.OctobaConfig) []string {
	if cfg == nil {
		return nil
	}

	seen := make(map[string]struct{})
	for index := range cfg.Spec.Triggers {
		workflow := &cfg.Spec.Triggers[index]
		for _, subject := range workflow.Subjects {
			addStreamSubject(seen, subject)
		}
		addWorkflowStreamSubjects(seen, workflow)
	}
	for index := range cfg.Spec.Schedule {
		addWorkflowStreamSubjects(seen, &cfg.Spec.Schedule[index])
	}
	for index := range cfg.Spec.Webhooks {
		addStreamSubject(seen, cfg.Spec.Webhooks[index].Subject)
	}

	required := make([]string, 0, len(seen))
	for subject := range seen {
		required = append(required, subject)
	}
	sort.Strings(required)
	return required
}

func addWorkflowStreamSubjects(seen map[string]struct{}, workflow *apply.OctobaWorkflow) {
	for _, output := range workflow.Out {
		addStreamSubject(seen, output.Subject)
	}
	if workflow.DeadLetter != nil {
		addStreamSubject(seen, workflow.DeadLetter.Subject)
	}
}

func (r *Reconciler) reconcileStream(ctx context.Context, cfg *apply.OctobaConfig) (*nats.StreamInfo, error) {
	if r.Stream == nil {
		return nil, nil
	}

	required := ConfigStreamSubjects(cfg)
	info, err := apply.AddStreamSubjects(
		ctx,
		r.Stream,
		r.Leases,
		cfg.Spec.OctobaNamespace,
		r.Cluster.NATS.Stream,
		required,
		r.LeaseOptions,
	)
	if err != nil {
		return nil, conditionError(
			ReasonStreamRejectedSubject,
			"register stream subjects for OctobaConfig %q: %v",
			cfg.Name,
			err,
		)
	}

	epochChanged := !apply.SameStreamEpoch(cfg.Status.Epoch, info.Created)
	recordActivation(cfg, info, required)
	if epochChanged {
		cfg.Status.Conditions = []apply.OctobaCondition{
			newReadyCondition(cfg, ReasonStreamEpochChanged, "Stream is new; rebuilding the consumer"),
		}
	}
	return info, nil
}

func recordActivation(cfg *apply.OctobaConfig, info *nats.StreamInfo, registered []string) {
	previous := cfg.Status.Patterns
	if !apply.SameStreamEpoch(cfg.Status.Epoch, info.Created) {
		previous = nil
		cfg.Status.Resume = 0
	}

	workflows := make(map[string][]string, len(cfg.Spec.Triggers))
	for index := range cfg.Spec.Triggers {
		workflow := &cfg.Spec.Triggers[index]
		workflows[workflow.Name] = workflow.Subjects
	}

	cfg.Status.Epoch = info.Created.UTC().Format(time.RFC3339)
	cfg.Status.RegisteredSubjects = append([]string(nil), registered...)
	cfg.Status.Patterns = subjects.UpdateSequences(previous, workflows, info.State.LastSeq+1)
}

func addStreamSubject(seen map[string]struct{}, subject string) {
	if subject == "" {
		return
	}
	seen[subject] = struct{}{}
}
