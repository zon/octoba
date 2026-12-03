package dispatcher

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/nats-io/nats.go"
)

// PlanExecutor performs the client calls for a reconciliation plan.
type PlanExecutor struct {
	JetStream JetStream
	Stream    string
	AckWait   time.Duration
}

// Execute runs every operation. A failure is returned for its ConfigMap and
// does not stop the remaining operations.
func (e *PlanExecutor) Execute(ctx context.Context, plan *Plan) []Failure {
	if plan == nil {
		return nil
	}

	failures := make([]Failure, 0, len(plan.Failures))
	failures = append(failures, plan.Failures...)
	for _, operation := range plan.Operations {
		if err := ctx.Err(); err != nil {
			failures = append(failures, Failure{ConfigMap: operation.ConfigMap, Err: err})
			continue
		}
		if err := e.execute(operation); err != nil {
			failures = append(failures, Failure{ConfigMap: operation.ConfigMap, Err: err})
		}
	}
	return failures
}

func (e *PlanExecutor) execute(operation Operation) error {
	switch operation.Action {
	case ActionEnsureConsumer:
		return e.ensureConsumer(operation.Consumer)
	default:
		return fmt.Errorf("unknown action %q", operation.Action)
	}
}

func (e *PlanExecutor) ensureConsumer(spec ConsumerSpec) error {
	if e.JetStream == nil {
		return fmt.Errorf("ensure consumer %q: JetStream client is nil", spec.Name)
	}

	info, err := e.JetStream.ConsumerInfo(e.Stream, spec.Name)
	if err == nil && info != nil {
		return nil
	}
	if err != nil && !errors.Is(err, nats.ErrConsumerNotFound) {
		return fmt.Errorf("inspect consumer %q on stream %q: %w", spec.Name, e.Stream, err)
	}

	_, err = e.JetStream.AddConsumer(e.Stream, &nats.ConsumerConfig{
		Durable:        spec.Name,
		Name:           spec.Name,
		Description:    spec.Description,
		DeliverPolicy:  nats.DeliverByStartSequencePolicy,
		OptStartSeq:    spec.StartSequence,
		AckPolicy:      nats.AckExplicitPolicy,
		AckWait:        e.AckWait,
		MaxDeliver:     -1,
		MaxAckPending:  1,
		FilterSubjects: append([]string(nil), spec.Filters...),
	})
	if errors.Is(err, nats.ErrConsumerNameAlreadyInUse) {
		return nil
	}
	var apiError *nats.APIError
	if errors.As(err, &apiError) && apiError.ErrorCode == nats.JSErrCodeConsumerAlreadyExists {
		return nil
	}
	if err != nil {
		return fmt.Errorf("create consumer %q on stream %q: %w", spec.Name, e.Stream, err)
	}
	return nil
}
