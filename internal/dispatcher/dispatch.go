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
	Matched      []string
	Created      []string
	Acknowledged bool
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

// Dispatch creates one Workflow for each matching workflow and reports whether
// the message can be acknowledged.
func Dispatch(
	ctx context.Context,
	workflows WorkflowCreator,
	stream string,
	config Config,
	message Message,
) (DispatchResult, error) {
	names := matchingWorkflows(config, message.Subject, message.Sequence)
	result := DispatchResult{Matched: names, Created: make([]string, 0, len(names))}
	if len(names) == 0 {
		result.Acknowledged = true
		return result, nil
	}
	if workflows == nil {
		return result, fmt.Errorf("dispatch message: Workflow creator is nil")
	}

	var failures []error
	for _, name := range names {
		workflow := config.Workflows[name]
		err := workflows.CreateWorkflow(ctx, Workflow{
			Name:       WorkflowName(name, stream, config.Epoch, message.Sequence),
			Namespace:  workflow.Namespace,
			Template:   name,
			Parameters: workflowParameters(stream, config.Epoch, message, name, workflow.Namespace),
		})
		if err != nil && !apierrors.IsAlreadyExists(err) {
			failures = append(failures, fmt.Errorf("create Workflow for %q: %w", name, err))
			continue
		}
		result.Created = append(result.Created, name)
	}

	result.Acknowledged = len(failures) == 0
	return result, errors.Join(failures...)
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
