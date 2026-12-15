package controller

import (
	"context"
	"errors"
	"time"

	"github.com/nats-io/nats.go"
	"github.com/zon/octoba/internal/apply"
	"github.com/zon/octoba/internal/subjects"
)

// ReasonConsumerFailed reports that the controller could not manage a consumer.
const ReasonConsumerFailed = "ConsumerFailed"

// TimeoutAddedToAckWait keeps message acknowledgment longer than the longest
// dispatch attempt.
const TimeoutAddedToAckWait = time.Minute

// ConsumerClient is the subset of a JetStream client that consumer management
// needs.
type ConsumerClient interface {
	ConsumerInfo(stream, consumer string, options ...nats.JSOpt) (*nats.ConsumerInfo, error)
	AddConsumer(stream string, config *nats.ConsumerConfig, options ...nats.JSOpt) (*nats.ConsumerInfo, error)
	DeleteConsumer(stream, consumer string, options ...nats.JSOpt) error
}

// ConsumerName returns the durable consumer name for a config.
func ConsumerName(cfg *apply.OctobaConfig) string {
	if cfg == nil {
		return ""
	}
	return apply.RenderConsumerName(identifier(cfg), cfg.Name)
}

// ConfigFilters returns the consumer filter list for a config. It holds each
// workflow subject pattern once and drops a pattern a broader one covers.
func ConfigFilters(cfg *apply.OctobaConfig) []string {
	if cfg == nil {
		return nil
	}

	patterns := make([]string, 0, len(cfg.Spec.Triggers))
	for index := range cfg.Spec.Triggers {
		patterns = append(patterns, cfg.Spec.Triggers[index].Subjects...)
	}
	return subjects.ReduceFilters(patterns)
}

type consumerStatus struct {
	epoch    string
	consumer string
	resume   uint64
	patterns subjects.Sequences
}

func consumerStatusOf(cfg *apply.OctobaConfig) consumerStatus {
	if cfg == nil {
		return consumerStatus{}
	}
	return consumerStatus{
		epoch:    cfg.Status.Epoch,
		consumer: cfg.Status.Consumer,
		resume:   cfg.Status.Resume,
		patterns: copySequences(cfg.Status.Patterns),
	}
}

func copySequences(sequences subjects.Sequences) subjects.Sequences {
	if sequences == nil {
		return nil
	}

	copied := make(subjects.Sequences, len(sequences))
	for name, patterns := range sequences {
		copied[name] = make(map[string]uint64, len(patterns))
		for pattern, sequence := range patterns {
			copied[name][pattern] = sequence
		}
	}
	return copied
}

func (r *Reconciler) reconcileConsumer(
	ctx context.Context,
	cfg *apply.OctobaConfig,
	previous consumerStatus,
	stream *nats.StreamInfo,
) error {
	client := r.consumerClient()
	if client == nil {
		return nil
	}

	name := ConsumerName(cfg)
	filters := ConfigFilters(cfg)
	streamName := r.Cluster.NATS.Stream

	if previous.consumer != "" && previous.consumer != name {
		if err := validateConsumerFilters(filters, stream); err != nil {
			return err
		}
		if err := r.deleteConsumer(streamName, previous.consumer); err != nil {
			return err
		}
	}

	if len(filters) == 0 {
		cfg.Status.Consumer = ""
		r.stopDispatch(cfg)
		return r.deleteConsumer(streamName, name)
	}
	cfg.Status.Consumer = name

	info, err := client.ConsumerInfo(streamName, name)
	if err != nil && !errors.Is(err, nats.ErrConsumerNotFound) {
		return conditionError(
			ReasonConsumerFailed,
			"read consumer %q on stream %q: %v",
			name,
			streamName,
			err,
		)
	}

	current := consumerStatusOf(cfg)
	epochChanged := stream != nil && !apply.SameStreamEpoch(previous.epoch, stream.Created)
	changed := epochChanged || !sameConsumerStatus(previous, current, name)

	if err == nil && info != nil {
		if !changed && consumerMatchesStatus(info, cfg.Status.Resume, filters) {
			return nil
		}
		if err := validateConsumerFilters(filters, stream); err != nil {
			return err
		}
		position := ConsumerPosition(info)
		if !changed {
			position = cfg.Status.Resume
		}
		start := startSequence(position, previous, current)
		cfg.Status.Resume = start
		if err := r.updateStatus(ctx, cfg); err != nil {
			return err
		}
		r.stopDispatch(cfg)
		if err := r.deleteConsumer(streamName, name); err != nil {
			return err
		}
		return r.addConsumer(streamName, cfg, start, filters)
	}

	if err := validateConsumerFilters(filters, stream); err != nil {
		return err
	}
	start := startSequence(previous.resume, previous, current)
	cfg.Status.Resume = start
	if changed {
		if err := r.updateStatus(ctx, cfg); err != nil {
			return err
		}
	}
	r.stopDispatch(cfg)
	return r.addConsumer(streamName, cfg, start, filters)
}

func (r *Reconciler) stopDispatch(cfg *apply.OctobaConfig) {
	if r.Dispatch != nil {
		r.Dispatch.Stop(dispatchKey(cfg))
	}
}

// ConsumerPosition returns the next stream sequence after the consumer's
// acknowledgment floor, or its start sequence when it has no acknowledgment.
func ConsumerPosition(info *nats.ConsumerInfo) uint64 {
	if info == nil {
		return 0
	}
	if info.AckFloor.Stream == 0 {
		return info.Config.OptStartSeq
	}
	return info.AckFloor.Stream + 1
}

func sameConsumerStatus(previous, current consumerStatus, name string) bool {
	if previous.consumer != name || previous.epoch != current.epoch {
		return false
	}
	if len(previous.patterns) != len(current.patterns) {
		return false
	}
	for workflow, patterns := range current.patterns {
		recorded, ok := previous.patterns[workflow]
		if !ok || len(recorded) != len(patterns) {
			return false
		}
		for pattern, sequence := range patterns {
			if recorded[pattern] != sequence {
				return false
			}
		}
	}
	return true
}

func consumerMatchesStatus(info *nats.ConsumerInfo, resume uint64, filters []string) bool {
	if info == nil || info.Config.OptStartSeq != resume {
		return false
	}
	return sameFilters(info, filters)
}

func sameFilters(info *nats.ConsumerInfo, filters []string) bool {
	if info == nil || len(info.Config.FilterSubjects) != len(filters) {
		return false
	}
	present := make(map[string]struct{}, len(filters))
	for _, filter := range filters {
		present[filter] = struct{}{}
	}
	for _, filter := range info.Config.FilterSubjects {
		if _, ok := present[filter]; !ok {
			return false
		}
	}
	return true
}

// startSequence returns the lower of the old position and the earliest added or
// changed activation. It is at least one.
func startSequence(oldPosition uint64, previous, current consumerStatus) uint64 {
	start := oldPosition
	if earliest, ok := earliestChangedActivation(previous, current); ok && (start == 0 || earliest < start) {
		start = earliest
	}
	if start < 1 {
		return 1
	}
	return start
}

func earliestChangedActivation(previous, current consumerStatus) (uint64, bool) {
	epochChanged := previous.consumer == "" || previous.epoch != current.epoch
	changed := false
	var earliest uint64

	for workflow, patterns := range current.patterns {
		recorded := previous.patterns[workflow]
		for pattern, activation := range patterns {
			sequence, ok := recorded[pattern]
			if !epochChanged && ok && sequence == activation {
				continue
			}
			if !changed || activation < earliest {
				earliest = activation
				changed = true
			}
		}
	}
	return earliest, changed
}

func validateConsumerFilters(filters []string, stream *nats.StreamInfo) error {
	if stream == nil {
		return nil
	}
	for _, filter := range filters {
		if err := subjects.ValidatePattern(filter); err != nil {
			return conditionError(ReasonStreamRejectedSubject, "consumer filter: %v", err)
		}
		if !coveredByStream(filter, stream.Config.Subjects) {
			return conditionError(
				ReasonStreamRejectedSubject,
				"consumer filter %q is not covered by stream subjects %v",
				filter,
				stream.Config.Subjects,
			)
		}
	}
	return nil
}

func coveredByStream(filter string, streamSubjects []string) bool {
	for _, streamSubject := range streamSubjects {
		if subjects.Covers(streamSubject, filter) {
			return true
		}
	}
	return false
}

func (r *Reconciler) consumerClient() ConsumerClient {
	if r.Consumers != nil {
		return r.Consumers
	}
	if value, ok := r.Stream.(ConsumerClient); ok {
		return value
	}
	return nil
}

func (r *Reconciler) addConsumer(
	stream string,
	cfg *apply.OctobaConfig,
	start uint64,
	filters []string,
) error {
	client := r.consumerClient()
	if client == nil {
		return nil
	}

	description := repositoryAnnotation(cfg)
	if description == "" {
		description = identifier(cfg)
	}
	name := ConsumerName(cfg)
	_, err := client.AddConsumer(stream, &nats.ConsumerConfig{
		Durable:        name,
		Name:           name,
		Description:    description,
		DeliverPolicy:  nats.DeliverByStartSequencePolicy,
		OptStartSeq:    start,
		AckPolicy:      nats.AckExplicitPolicy,
		AckWait:        r.consumerAckWait(),
		MaxDeliver:     -1,
		MaxAckPending:  1,
		FilterSubjects: append([]string(nil), filters...),
	})
	if isConsumerExists(err) {
		return nil
	}
	if err != nil {
		return conditionError(
			ReasonConsumerFailed,
			"create consumer %q on stream %q: %v",
			name,
			stream,
			err,
		)
	}
	return nil
}

func (r *Reconciler) deleteConsumer(stream, name string) error {
	client := r.consumerClient()
	if client == nil {
		return nil
	}
	if err := client.DeleteConsumer(stream, name); err != nil && !errors.Is(err, nats.ErrConsumerNotFound) {
		return conditionError(
			ReasonConsumerFailed,
			"delete consumer %q on stream %q: %v",
			name,
			stream,
			err,
		)
	}
	return nil
}

func (r *Reconciler) consumerAckWait() time.Duration {
	if r.Cluster != nil {
		timeout, err := time.ParseDuration(r.Cluster.Limits.DispatchTimeout)
		if err == nil && timeout > 0 {
			return timeout + TimeoutAddedToAckWait
		}
	}
	return TimeoutAddedToAckWait
}

func isConsumerExists(err error) bool {
	if err == nil {
		return false
	}
	if errors.Is(err, nats.ErrConsumerNameAlreadyInUse) {
		return true
	}
	var apiError *nats.APIError
	return errors.As(err, &apiError) && apiError.ErrorCode == nats.JSErrCodeConsumerAlreadyExists
}
