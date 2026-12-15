package dispatcher

import (
	"context"
	"errors"
	"fmt"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/nats-io/nats.go"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
)

const (
	workflowParameterStream    = "stream"
	workflowParameterEpoch     = "epoch"
	workflowParameterSequence  = "sequence"
	workflowParameterSubject   = "subject"
	workflowParameterNamespace = "namespace"
	workflowParameterName      = "name"

	maxWorkflowNameLength = 63
)

var workflowParameterNames = []string{
	workflowParameterStream,
	workflowParameterEpoch,
	workflowParameterSequence,
	workflowParameterSubject,
	workflowParameterNamespace,
	workflowParameterName,
}

// Message is one stream message delivered to the dispatcher.
type Message struct {
	Subject   string
	Sequence  uint64
	Timestamp time.Time
	Delivery  int
	Data      []byte
	Headers   nats.Header
}

// DispatchResult records how a message matched and resolved workflows.
type DispatchResult struct {
	Matched          []string
	Created          []string
	Resolved         []string
	DeadLettered     []string
	DeadLetterFailed []string
	Abandoned        []string
	Acknowledged     bool
}

// DispatchOptions bounds retries and supplies the dispatch dependencies.
type DispatchOptions struct {
	Attempts    int
	Timeout     time.Duration
	Now         time.Time
	DeadLetters DeadLetterPublisher
	Metrics     DispatchMetrics
}

// WorkflowName derives a deterministic Workflow name from the configured name,
// stream, epoch, and message sequence. The name fits the Kubernetes label limit.
func WorkflowName(configuredName, stream, epoch string, sequence uint64) string {
	hash := shortHash(strings.Join([]string{
		configuredName,
		stream,
		epoch,
		strconv.FormatUint(sequence, 10),
	}, "\x00"))
	suffix := "-" + hash
	maxPrefix := maxWorkflowNameLength - len(suffix)
	prefix := configuredName
	if len(prefix) > maxPrefix {
		prefix = prefix[:maxPrefix]
	}
	prefix = strings.TrimRight(prefix, "-")
	if prefix == "" {
		return hash
	}
	return prefix + suffix
}

// Dispatch creates one Workflow for each matching workflow, retries unresolved
// workflows until the attempt limit or deadline, and reports whether the
// message can be acknowledged.
func Dispatch(
	ctx context.Context,
	workflows WorkflowCreator,
	stream string,
	config Config,
	message Message,
	options ...DispatchOptions,
) (DispatchResult, error) {
	var opts DispatchOptions
	if len(options) > 0 {
		opts = options[0]
	}
	now := opts.Now
	if now.IsZero() {
		now = time.Now()
	}

	names := matchingWorkflows(config, message.Subject, message.Sequence)
	result := DispatchResult{
		Matched:          names,
		Created:          make([]string, 0, len(names)),
		Resolved:         make([]string, 0, len(names)),
		DeadLettered:     make([]string, 0),
		DeadLetterFailed: make([]string, 0),
		Abandoned:        make([]string, 0),
	}
	if len(names) == 0 {
		result.Acknowledged = true
		return result, nil
	}
	if workflows == nil {
		return result, fmt.Errorf("dispatch message: Workflow creator is nil")
	}

	expired := dispatchDeadlinePassed(opts, message, now)
	exhausted := dispatchAttemptsExhausted(opts, message)
	stop := expired || exhausted
	failures := make(map[string]error)
	var unresolved []string

	for _, name := range names {
		workflow := config.Workflows[name]
		request := Workflow{
			Name:       WorkflowName(name, stream, config.Epoch, message.Sequence),
			Namespace:  workflow.Namespace,
			Template:   name,
			Parameters: workflowParameters(stream, config.Epoch, message, name, workflow.Namespace),
		}
		exists, err := dispatchWorkflowExists(ctx, workflows, request)
		if err != nil {
			failures[name] = fmt.Errorf("find Workflow for %q: %w", name, err)
			unresolved = append(unresolved, name)
			continue
		}
		if exists {
			result.Created = append(result.Created, name)
			result.Resolved = append(result.Resolved, name)
			continue
		}
		if stop {
			unresolved = append(unresolved, name)
			continue
		}
		if err := workflows.CreateWorkflow(ctx, request); err != nil && !apierrors.IsAlreadyExists(err) {
			failures[name] = fmt.Errorf("create Workflow for %q: %w", name, err)
			unresolved = append(unresolved, name)
			continue
		}
		result.Created = append(result.Created, name)
		result.Resolved = append(result.Resolved, name)
	}

	if len(unresolved) == 0 {
		result.Acknowledged = true
		return result, nil
	}

	terminal := stop || dispatchAttemptsExhaustedAfterFailure(opts, message)
	if !terminal {
		return result, dispatchFailures(unresolved, failures)
	}
	return resolveDispatchFailures(ctx, stream, config, message, opts, now, result, unresolved, failures)
}

func resolveDispatchFailures(
	ctx context.Context,
	stream string,
	config Config,
	message Message,
	opts DispatchOptions,
	now time.Time,
	result DispatchResult,
	unresolved []string,
	failures map[string]error,
) (DispatchResult, error) {
	var terminalFailures []error
	deadlinePassed := dispatchDeadlinePassed(opts, message, now)
	for _, name := range unresolved {
		workflow := config.Workflows[name]
		failure := failures[name]
		if failure == nil {
			failure = dispatchTerminalFailure(opts, message, now)
		}
		if workflow.DeadLetter == "" {
			result.Abandoned = append(result.Abandoned, name)
			result.Resolved = append(result.Resolved, name)
			if opts.Metrics != nil {
				opts.Metrics.IncDispatchAbandoned(name)
			}
			continue
		}
		if opts.DeadLetters == nil {
			if deadlinePassed {
				terminalFailures = append(terminalFailures, recordDeadLetterFailure(opts, name, errors.New("publisher is nil"), &result))
				continue
			}
			terminalFailures = append(terminalFailures, fmt.Errorf("publish dead letter for %q: publisher is nil", name))
			continue
		}
		err := opts.DeadLetters.PublishDispatchDeadLetter(ctx, DispatchDeadLetter{
			Config:    config,
			Stream:    stream,
			Message:   message,
			Workflow:  name,
			Namespace: workflow.Namespace,
			Attempt:   dispatchAttempt(opts, message),
			Error:     failure,
			Time:      now,
		})
		if err != nil {
			if deadlinePassed {
				terminalFailures = append(terminalFailures, recordDeadLetterFailure(opts, name, err, &result))
				continue
			}
			terminalFailures = append(terminalFailures, fmt.Errorf("publish dead letter for %q: %w", name, err))
			continue
		}
		result.DeadLettered = append(result.DeadLettered, name)
		result.Resolved = append(result.Resolved, name)
	}

	result.Acknowledged = len(result.Resolved)+len(result.DeadLetterFailed) == len(result.Matched)
	return result, errors.Join(terminalFailures...)
}

func recordDeadLetterFailure(opts DispatchOptions, workflow string, err error, result *DispatchResult) error {
	if opts.Metrics != nil {
		opts.Metrics.IncDeadLetterFailed(workflow)
	}
	result.DeadLetterFailed = append(result.DeadLetterFailed, workflow)
	return fmt.Errorf("publish dead letter for %q: %w", workflow, err)
}

func dispatchWorkflowExists(ctx context.Context, workflows WorkflowCreator, workflow Workflow) (bool, error) {
	finder, ok := workflows.(WorkflowFinder)
	if !ok {
		return false, nil
	}
	return finder.WorkflowExists(ctx, workflow.Name, workflow.Namespace)
}

func dispatchDeadlinePassed(opts DispatchOptions, message Message, now time.Time) bool {
	if opts.Timeout <= 0 || message.Timestamp.IsZero() {
		return false
	}
	return !now.Before(message.Timestamp.Add(opts.Timeout))
}

func dispatchAttemptsExhausted(opts DispatchOptions, message Message) bool {
	return opts.Attempts > 0 && message.Delivery > opts.Attempts
}

func dispatchAttemptsExhaustedAfterFailure(opts DispatchOptions, message Message) bool {
	return opts.Attempts > 0 && message.Delivery >= opts.Attempts
}

func dispatchAttempt(opts DispatchOptions, message Message) int {
	attempt := message.Delivery
	if opts.Attempts > 0 && attempt > opts.Attempts {
		attempt = opts.Attempts
	}
	if attempt < 1 {
		return 1
	}
	return attempt
}

func dispatchTerminalFailure(opts DispatchOptions, message Message, now time.Time) error {
	if dispatchDeadlinePassed(opts, message, now) {
		return fmt.Errorf("dispatch deadline %s passed", opts.Timeout)
	}
	return fmt.Errorf("dispatch attempts exhausted after %d deliveries", message.Delivery)
}

func dispatchFailures(names []string, failures map[string]error) error {
	var joined []error
	for _, name := range names {
		if err := failures[name]; err != nil {
			joined = append(joined, err)
		}
	}
	return errors.Join(joined...)
}

func matchingWorkflows(config Config, subject string, sequence uint64) []string {
	names := make([]string, 0, len(config.Workflows))
	for name, workflow := range config.Workflows {
		if workflow.Triggers(subject, sequence) {
			names = append(names, name)
		}
	}
	sort.Strings(names)
	return names
}

func workflowParameters(stream, epoch string, message Message, workflowName, namespace string) map[string]string {
	return map[string]string{
		workflowParameterStream:    stream,
		workflowParameterEpoch:     epoch,
		workflowParameterSequence:  strconv.FormatUint(message.Sequence, 10),
		workflowParameterSubject:   message.Subject,
		workflowParameterNamespace: namespace,
		workflowParameterName:      workflowName,
	}
}
