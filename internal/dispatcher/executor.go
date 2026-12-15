package dispatcher

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/nats-io/nats.go"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
)

const (
	minNakDelay = time.Second
	maxNakDelay = time.Minute
)

// PlanExecutor performs the client calls for a reconciliation plan.
type PlanExecutor struct {
	JetStream JetStream
	States    StateStore
	Stream    string
	AckWait   time.Duration
}

// Execute runs every operation. A failure is returned for its ConfigMap and
// stops the remaining operations for that ConfigMap without stopping the others.
func (e *PlanExecutor) Execute(ctx context.Context, plan *Plan) []Failure {
	if plan == nil {
		return nil
	}

	failures := make([]Failure, 0, len(plan.Failures))
	failures = append(failures, plan.Failures...)
	blocked := map[string]error{}
	if ctx.Err() == nil {
		blocked = e.validateReplacements(ctx, plan.Operations)
	}
	failed := make(map[string]bool, len(blocked))

	for _, operation := range plan.Operations {
		if failed[operation.ConfigMap] {
			continue
		}
		if err, ok := blocked[operation.ConfigMap]; ok {
			failures = append(failures, Failure{ConfigMap: operation.ConfigMap, Err: err})
			failed[operation.ConfigMap] = true
			continue
		}
		if err := ctx.Err(); err != nil {
			failures = append(failures, Failure{ConfigMap: operation.ConfigMap, Err: err})
			failed[operation.ConfigMap] = true
			continue
		}
		if err := e.execute(ctx, operation); err != nil {
			failures = append(failures, Failure{ConfigMap: operation.ConfigMap, Err: err})
			failed[operation.ConfigMap] = true
		}
	}
	return failures
}

func (e *PlanExecutor) validateReplacements(ctx context.Context, operations []Operation) map[string]error {
	blocked := make(map[string]error)
	var streamSubjects []string
	loaded := false

	for _, operation := range operations {
		if operation.Action != ActionEnsureConsumer || !operation.Replace {
			continue
		}
		if _, ok := blocked[operation.ConfigMap]; ok {
			continue
		}
		if !loaded {
			var err error
			streamSubjects, err = e.streamSubjects(ctx)
			if err != nil {
				blocked[operation.ConfigMap] = err
				continue
			}
			loaded = true
		}
		if err := validateFilters(operation.Consumer.Filters, streamSubjects); err != nil {
			blocked[operation.ConfigMap] = fmt.Errorf("consumer %q: %w", operation.Consumer.Name, err)
		}
	}
	return blocked
}

func (e *PlanExecutor) streamSubjects(ctx context.Context) ([]string, error) {
	if e.JetStream == nil {
		return nil, fmt.Errorf("read stream %q: JetStream client is nil", e.Stream)
	}
	info, err := e.JetStream.StreamInfo(e.Stream, nats.Context(ctx))
	if err != nil {
		return nil, fmt.Errorf("read stream %q: %w", e.Stream, err)
	}
	if info == nil {
		return nil, fmt.Errorf("read stream %q: no stream info", e.Stream)
	}
	return info.Config.Subjects, nil
}

func (e *PlanExecutor) execute(ctx context.Context, operation Operation) error {
	switch operation.Action {
	case ActionEnsureConsumer:
		return e.ensureConsumer(ctx, operation.Consumer, operation.Replace)
	case ActionDeleteConsumer:
		return e.deleteConsumer(ctx, operation.Consumer.Name)
	case ActionWriteState:
		return e.writeState(ctx, operation)
	case ActionDeleteState:
		return e.deleteState(ctx, operation)
	default:
		return fmt.Errorf("unknown action %q", operation.Action)
	}
}

func (e *PlanExecutor) ensureConsumer(ctx context.Context, spec ConsumerSpec, replace bool) error {
	if e.JetStream == nil {
		return fmt.Errorf("ensure consumer %q: JetStream client is nil", spec.Name)
	}

	config := e.consumerConfig(spec)
	info, err := e.JetStream.ConsumerInfo(e.Stream, spec.Name, nats.Context(ctx))
	if err == nil && info != nil {
		if !replace || consumerConfigMatches(info.Config, config) {
			return nil
		}
		if err := e.deleteConsumer(ctx, spec.Name); err != nil {
			return err
		}
	} else if err != nil && !errors.Is(err, nats.ErrConsumerNotFound) {
		return fmt.Errorf("inspect consumer %q on stream %q: %w", spec.Name, e.Stream, err)
	}

	_, err = e.JetStream.AddConsumer(e.Stream, config, nats.Context(ctx))
	if consumerAlreadyExists(err) && !replace {
		return nil
	}
	if err != nil {
		return fmt.Errorf("create consumer %q on stream %q: %w", spec.Name, e.Stream, err)
	}
	return nil
}

func (e *PlanExecutor) consumerConfig(spec ConsumerSpec) *nats.ConsumerConfig {
	return &nats.ConsumerConfig{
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
	}
}

func consumerConfigMatches(existing nats.ConsumerConfig, wanted *nats.ConsumerConfig) bool {
	return existing.Description == wanted.Description &&
		existing.DeliverPolicy == wanted.DeliverPolicy &&
		existing.OptStartSeq == wanted.OptStartSeq &&
		existing.AckPolicy == wanted.AckPolicy &&
		existing.AckWait == wanted.AckWait &&
		existing.MaxDeliver == wanted.MaxDeliver &&
		existing.MaxAckPending == wanted.MaxAckPending &&
		sameStrings(existing.FilterSubjects, wanted.FilterSubjects)
}

func consumerAlreadyExists(err error) bool {
	if errors.Is(err, nats.ErrConsumerNameAlreadyInUse) {
		return true
	}
	var apiError *nats.APIError
	return errors.As(err, &apiError) && apiError.ErrorCode == nats.JSErrCodeConsumerAlreadyExists
}

func (e *PlanExecutor) deleteConsumer(ctx context.Context, name string) error {
	if e.JetStream == nil {
		return fmt.Errorf("delete consumer %q: JetStream client is nil", name)
	}
	if err := e.JetStream.DeleteConsumer(e.Stream, name, nats.Context(ctx)); err != nil && !errors.Is(err, nats.ErrConsumerNotFound) {
		return fmt.Errorf("delete consumer %q on stream %q: %w", name, e.Stream, err)
	}
	return nil
}

func (e *PlanExecutor) writeState(ctx context.Context, operation Operation) error {
	if operation.StateConfigMap == nil {
		return fmt.Errorf("write state: state ConfigMap is nil")
	}
	if e.States == nil {
		return fmt.Errorf("write state %q: state store is nil", operation.StateConfigMap.Name)
	}

	var err error
	if operation.CreateState {
		_, err = e.States.CreateConfigMap(ctx, operation.StateConfigMap)
	} else {
		_, err = e.States.UpdateConfigMap(ctx, operation.StateConfigMap)
	}
	if err != nil {
		return fmt.Errorf("write state ConfigMap %q: %w", operation.StateConfigMap.Name, err)
	}
	return nil
}

func (e *PlanExecutor) deleteState(ctx context.Context, operation Operation) error {
	if operation.StateConfigMap == nil {
		return fmt.Errorf("delete state: state ConfigMap is nil")
	}
	if e.States == nil {
		return fmt.Errorf("delete state %q: state store is nil", operation.StateConfigMap.Name)
	}

	err := e.States.DeleteConfigMap(ctx, operation.StateConfigMap.Namespace, operation.StateConfigMap.Name)
	if err != nil && !apierrors.IsNotFound(err) {
		return fmt.Errorf("delete state ConfigMap %q: %w", operation.StateConfigMap.Name, err)
	}
	return nil
}

// NakDelay returns the bounded backoff for a retryable dispatch failure.
func NakDelay(attempt int) time.Duration {
	if attempt < 1 {
		attempt = 1
	}
	delay := minNakDelay
	for step := 1; step < attempt && delay < maxNakDelay; step++ {
		delay *= 2
	}
	if delay > maxNakDelay {
		return maxNakDelay
	}
	return delay
}
