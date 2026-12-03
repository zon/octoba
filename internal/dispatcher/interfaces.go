package dispatcher

import (
	"context"
	"time"

	"github.com/nats-io/nats.go"
	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/watch"
)

// Kubernetes reads and watches the dispatcher ConfigMaps.
type Kubernetes interface {
	ListConfigMaps(ctx context.Context, options metav1.ListOptions) (*corev1.ConfigMapList, error)
	WatchConfigMaps(ctx context.Context, options metav1.ListOptions) (watch.Interface, error)
}

// StateStore reads, writes, and deletes dispatcher state ConfigMaps.
type StateStore interface {
	GetConfigMap(ctx context.Context, namespace, name string) (*corev1.ConfigMap, error)
	CreateConfigMap(ctx context.Context, configMap *corev1.ConfigMap) (*corev1.ConfigMap, error)
	UpdateConfigMap(ctx context.Context, configMap *corev1.ConfigMap) (*corev1.ConfigMap, error)
	DeleteConfigMap(ctx context.Context, namespace, name string) error
}

// JetStream is the subset of the NATS JetStream client the dispatcher uses.
type JetStream interface {
	StreamInfo(name string, options ...nats.JSOpt) (*nats.StreamInfo, error)
	ConsumerInfo(stream, consumer string, options ...nats.JSOpt) (*nats.ConsumerInfo, error)
	ConsumerNames(stream string, options ...nats.JSOpt) <-chan string
	AddConsumer(stream string, config *nats.ConsumerConfig, options ...nats.JSOpt) (*nats.ConsumerInfo, error)
	DeleteConsumer(stream, consumer string, options ...nats.JSOpt) error
}

// MessageStream is a JetStream client that can pull messages from a consumer.
type MessageStream interface {
	JetStream
	PullSubscribe(subject, durable string, options ...nats.SubOpt) (PullSubscription, error)
}

// PullSubscription fetches messages from a durable pull consumer.
type PullSubscription interface {
	Fetch(batch int, options ...nats.PullOpt) ([]*nats.Msg, error)
	Unsubscribe() error
}

// WorkflowCreator creates a Workflow from a WorkflowTemplate.
type WorkflowCreator interface {
	CreateWorkflow(ctx context.Context, workflow Workflow) error
}

// WorkflowFinder reports whether a Workflow already exists.
type WorkflowFinder interface {
	WorkflowExists(ctx context.Context, name, namespace string) (bool, error)
}

// Workflow is the Workflow the dispatcher asks a WorkflowCreator to create.
type Workflow struct {
	Name       string
	Namespace  string
	Template   string
	Parameters map[string]string
}

// DispatchDeadLetter is an unresolved dispatch workflow with its failure.
type DispatchDeadLetter struct {
	Config    Config
	Stream    string
	Message   Message
	Workflow  string
	Namespace string
	Attempt   int
	Error     error
	Time      time.Time
}

// DeadLetterPublisher publishes a dead letter for an unresolved workflow.
type DeadLetterPublisher interface {
	PublishDispatchDeadLetter(ctx context.Context, deadLetter DispatchDeadLetter) error
}

// MessagePublisher publishes a message to JetStream.
type MessagePublisher interface {
	PublishMsg(message *nats.Msg, options ...nats.PubOpt) (*nats.PubAck, error)
}

// DispatchMetrics records dispatch outcomes.
type DispatchMetrics interface {
	IncDispatchAbandoned(workflow string)
	IncDeadLetterFailed(workflow string)
}

// Clock reads the current time.
type Clock interface {
	Now() time.Time
}

// SystemClock reads the system time.
type SystemClock struct{}

// Now returns the current time.
func (SystemClock) Now() time.Time {
	return time.Now()
}

// ErrorRecorder records a failed config file without stopping the others.
type ErrorRecorder interface {
	RecordConfigError(configMap string, err error)
}
