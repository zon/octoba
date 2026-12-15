package controller

import (
	"context"
	"fmt"
	"log"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/nats-io/nats.go"
	"github.com/zon/octoba/internal/apply"
	"github.com/zon/octoba/internal/dispatcher"
	"k8s.io/apimachinery/pkg/api/resource"
)

// MessageStream pulls messages from a durable consumer.
type MessageStream interface {
	PullSubscribe(subject, durable string, options ...nats.SubOpt) (dispatcher.PullSubscription, error)
}

// MessagePublisher publishes a NATS message.
type MessagePublisher interface {
	PublishMsg(message *nats.Msg, options ...nats.PubOpt) (*nats.PubAck, error)
}

// DispatchService pulls messages from the consumer of each reconciled config
// and turns them into Workflows.
type DispatchService struct {
	Messages    MessageStream
	StreamName  string
	Workflows   dispatcher.WorkflowCreator
	DeadLetters dispatcher.DeadLetterPublisher
	Metrics     dispatcher.DispatchMetrics
	Clock       dispatcher.Clock
	Attempts    int
	Timeout     time.Duration
	Logger      *log.Logger

	mu    sync.Mutex
	loops map[string]*dispatchLoop
}

type dispatchLoop struct {
	signature string
	cancel    context.CancelFunc
	done      chan struct{}
}

func (l *dispatchLoop) running() bool {
	if l == nil {
		return false
	}
	select {
	case <-l.done:
		return false
	default:
		return true
	}
}

// DispatchConfig returns the dispatch view of a reconciled config. It uses the
// activation sequences recorded in status so only active patterns trigger.
func DispatchConfig(cfg *apply.OctobaConfig) dispatcher.Config {
	config := dispatcher.Config{Workflows: make(map[string]dispatcher.WorkflowConfig)}
	if cfg == nil {
		return config
	}

	config.Epoch = cfg.Status.Epoch
	for index := range cfg.Spec.Triggers {
		workflow := &cfg.Spec.Triggers[index]
		patterns := copyPatterns(cfg.Status.Patterns[workflow.Name])
		deadLetter := ""
		if workflow.DeadLetter != nil {
			deadLetter = workflow.DeadLetter.Subject
		}
		config.Workflows[workflow.Name] = dispatcher.WorkflowConfig{
			Namespace:  cfg.Namespace,
			Patterns:   patterns,
			DeadLetter: deadLetter,
		}
	}
	return config
}

// Sync starts, restarts, or stops the dispatch loop for one config. A loop
// restarts only when its consumer or dispatch view changes.
func (s *DispatchService) Sync(ctx context.Context, cfg *apply.OctobaConfig) {
	if s == nil || cfg == nil {
		return
	}
	key := dispatchKey(cfg)
	if cfg.DeletionTimestamp != nil {
		s.Stop(key)
		return
	}

	consumer := cfg.Status.Consumer
	if consumer == "" {
		consumer = ConsumerName(cfg)
	}
	config := DispatchConfig(cfg)
	if s.Messages == nil || s.StreamName == "" || consumer == "" || len(config.Workflows) == 0 {
		s.Stop(key)
		return
	}

	signature := dispatchSignature(consumer, config)
	s.mu.Lock()
	if existing := s.loops[key]; existing != nil && existing.signature == signature && existing.running() {
		s.mu.Unlock()
		return
	}
	if s.loops == nil {
		s.loops = make(map[string]*dispatchLoop)
	}
	previous := s.loops[key]
	loopCtx, cancel := context.WithCancel(ctx)
	loop := &dispatchLoop{
		signature: signature,
		cancel:    cancel,
		done:      make(chan struct{}),
	}
	s.loops[key] = loop
	s.mu.Unlock()

	if previous != nil {
		previous.cancel()
	}
	go func() {
		defer close(loop.done)
		s.runLoop(loopCtx, consumer, config)
		s.mu.Lock()
		if s.loops[key] == loop {
			delete(s.loops, key)
		}
		s.mu.Unlock()
	}()
}

// Stop ends the dispatch loop for one config.
func (s *DispatchService) Stop(key string) {
	if s == nil {
		return
	}
	s.mu.Lock()
	loop := s.loops[key]
	delete(s.loops, key)
	s.mu.Unlock()
	if loop != nil {
		loop.cancel()
	}
}

// StopAll ends every dispatch loop.
func (s *DispatchService) StopAll() {
	if s == nil {
		return
	}
	s.mu.Lock()
	loops := s.loops
	s.loops = nil
	s.mu.Unlock()
	for _, loop := range loops {
		loop.cancel()
	}
}

// Reload stops every dispatch loop and applies the cluster settings the service
// reads.
func (s *DispatchService) Reload(cluster *apply.ClusterConfig) {
	if s == nil {
		return
	}
	s.stopAllAndWait()
	s.configure(cluster)
}

func dispatchSettingsChanged(previous, current *apply.ClusterConfig) bool {
	if previous == nil || current == nil {
		return true
	}
	return previous.NATS.Stream != current.NATS.Stream ||
		previous.Limits.NATSPayload != current.Limits.NATSPayload ||
		previous.Limits.DispatchAttempts != current.Limits.DispatchAttempts ||
		previous.Limits.DispatchTimeout != current.Limits.DispatchTimeout
}

const defaultDispatchTimeout = time.Hour

func (s *DispatchService) configure(cluster *apply.ClusterConfig) {
	if cluster == nil {
		return
	}
	s.StreamName = cluster.NATS.Stream
	s.Attempts = cluster.Limits.DispatchAttempts
	s.configureTimeout(cluster.Limits.DispatchTimeout)
	if publisher, ok := s.DeadLetters.(*dispatcher.NATSDeadLetterPublisher); ok {
		publisher.PayloadLimit = dispatchPayloadLimit(cluster, s.Messages)
	}
}

func (s *DispatchService) configureTimeout(value string) {
	timeout, err := time.ParseDuration(value)
	if err == nil && timeout > 0 {
		s.Timeout = timeout
		return
	}
	if err == nil {
		err = fmt.Errorf("duration must be positive")
	}
	s.logf("controller: invalid limits.dispatchTimeout %q: %v", value, err)
	if s.Timeout <= 0 {
		s.Timeout = defaultDispatchTimeout
	}
}

func (s *DispatchService) stopAllAndWait() {
	s.mu.Lock()
	loops := s.loops
	s.loops = nil
	s.mu.Unlock()
	for _, loop := range loops {
		loop.cancel()
	}
	for _, loop := range loops {
		<-loop.done
	}
}

func (s *DispatchService) now() time.Time {
	if s.Clock != nil {
		return s.Clock.Now()
	}
	return time.Now()
}

func (c *Controller) newDispatchService(
	cluster *apply.ClusterConfig,
) *DispatchService {
	messages := c.Messages
	if messages == nil {
		if value, ok := c.Stream.(MessageStream); ok {
			messages = value
		}
	}

	workflows := c.Workflows
	if workflows == nil && c.Dynamic != nil {
		workflows = dispatcher.NewWorkflowClient(c.Dynamic)
	}

	deadLetters := c.DeadLetters
	if deadLetters == nil {
		if publisher, ok := any(messages).(dispatcher.MessagePublisher); ok {
			deadLetters = &dispatcher.NATSDeadLetterPublisher{
				Publisher:    publisher,
				PayloadLimit: dispatchPayloadLimit(cluster, messages),
			}
		}
	}

	service := &DispatchService{
		Messages:    messages,
		Workflows:   workflows,
		DeadLetters: deadLetters,
		Metrics:     c.Metrics,
		Clock:       c.Clock,
		Logger:      c.Logger,
	}
	service.configure(cluster)
	return service
}

func dispatchPayloadLimit(cluster *apply.ClusterConfig, messages MessageStream) int64 {
	if cluster != nil && cluster.Limits.NATSPayload != "" {
		if quantity, err := resource.ParseQuantity(cluster.Limits.NATSPayload); err == nil {
			return quantity.Value()
		}
	}
	if provider, ok := any(messages).(interface{ MaxPayload() int64 }); ok {
		return provider.MaxPayload()
	}
	return 0
}

func dispatchKey(cfg *apply.OctobaConfig) string {
	if cfg == nil {
		return ""
	}
	return cfg.Namespace + "/" + cfg.Name
}

func copyPatterns(patterns map[string]uint64) map[string]uint64 {
	if len(patterns) == 0 {
		return nil
	}
	copied := make(map[string]uint64, len(patterns))
	for pattern, sequence := range patterns {
		copied[pattern] = sequence
	}
	return copied
}

func dispatchSignature(consumer string, config dispatcher.Config) string {
	var builder strings.Builder
	builder.WriteString(consumer)
	builder.WriteString("\x00")
	builder.WriteString(config.Epoch)

	names := make([]string, 0, len(config.Workflows))
	for name := range config.Workflows {
		names = append(names, name)
	}
	sort.Strings(names)
	for _, name := range names {
		workflow := config.Workflows[name]
		builder.WriteString("\x00")
		builder.WriteString(name)
		builder.WriteString("\x00")
		builder.WriteString(workflow.Namespace)
		builder.WriteString("\x00")
		builder.WriteString(workflow.DeadLetter)

		patterns := make([]string, 0, len(workflow.Patterns))
		for pattern := range workflow.Patterns {
			patterns = append(patterns, pattern)
		}
		sort.Strings(patterns)
		for _, pattern := range patterns {
			builder.WriteString("\x00")
			builder.WriteString(pattern)
			builder.WriteString("=")
			builder.WriteString(fmt.Sprint(workflow.Patterns[pattern]))
		}
	}
	return builder.String()
}
