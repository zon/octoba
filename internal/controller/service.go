package controller

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"os"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/nats-io/nats.go"
	"github.com/zon/octoba/internal/apply"
	"github.com/zon/octoba/internal/bootstrap"
	"github.com/zon/octoba/internal/dispatcher"
	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/runtime/schema"
	"k8s.io/client-go/dynamic"
	"k8s.io/client-go/dynamic/dynamicinformer"
	"k8s.io/client-go/kubernetes"
	typedcoordv1 "k8s.io/client-go/kubernetes/typed/coordination/v1"
	"k8s.io/client-go/tools/cache"
)

const (
	// DefaultResyncPeriod is how often the controller reconciles every config.
	DefaultResyncPeriod = time.Minute
	// EnvNamespace names the namespace the controller process runs in.
	EnvNamespace = "POD_NAMESPACE"
)

var (
	octobaConfigResource = schema.GroupVersionResource{
		Group:    "octoba.io",
		Version:  "v1alpha1",
		Resource: "octobaconfigs",
	}
	namespaceFile = "/var/run/secrets/kubernetes.io/serviceaccount/namespace"
)

// Controller watches OctobaConfig resources and reconciles them.
type Controller struct {
	Kubernetes   kubernetes.Interface
	Dynamic      dynamic.Interface
	Namespace    string
	ResyncPeriod time.Duration
	Logger       *log.Logger
	Stream       apply.StreamClient
	Consumers    ConsumerClient
	Leases       typedcoordv1.LeaseInterface
	LeaseOptions apply.StreamLeaseOptions
	Messages     MessageStream
	Workflows    dispatcher.WorkflowCreator
	DeadLetters  dispatcher.DeadLetterPublisher
	Metrics      dispatcher.DispatchMetrics
	Clock        dispatcher.Clock
	Dispatch     *DispatchService
	Connection   <-chan connectionEvent
	Closed       <-chan error
}

type configEvent struct {
	config  *apply.OctobaConfig
	deleted bool
}

type connectionEvent struct {
	connected bool
}

// Run reconciles every config and then follows watch events and periodic
// resyncs until the context is cancelled.
func (c *Controller) Run(ctx context.Context) error {
	if c.Kubernetes == nil {
		return fmt.Errorf("run controller: Kubernetes client is nil")
	}
	if c.Dynamic == nil {
		return fmt.Errorf("run controller: dynamic client is nil")
	}
	if c.Namespace == "" {
		return fmt.Errorf("run controller: namespace is required")
	}

	cluster, err := c.loadCluster(ctx)
	if err != nil {
		return err
	}
	stream, consumers, messages, closeStream, err := c.openStream(ctx, cluster)
	if err != nil {
		if ctx.Err() != nil {
			return nil
		}
		return err
	}
	defer closeStream()
	if c.Messages == nil {
		c.Messages = messages
	}

	reconciler := c.newReconciler(cluster)
	reconciler.Stream = stream
	reconciler.Consumers = consumers
	service := c.Dispatch
	if service == nil || service.Messages == nil {
		service = c.newDispatchService(cluster)
		c.Dispatch = service
	}
	reconciler.Dispatch = service
	if service != nil {
		defer service.StopAll()
	}
	events := make(chan configEvent, 128)
	configMapEvents := make(chan *corev1.ConfigMap, 16)

	runCtx, cancelRun := context.WithCancel(ctx)
	defer cancelRun()

	factory := dynamicinformer.NewDynamicSharedInformerFactory(c.Dynamic, c.resyncPeriod())
	informer := factory.ForResource(octobaConfigResource).Informer()
	_, err = informer.AddEventHandler(cache.ResourceEventHandlerFuncs{
		AddFunc: func(object interface{}) {
			c.enqueue(runCtx, events, object, false)
		},
		UpdateFunc: func(_, object interface{}) {
			c.enqueue(runCtx, events, object, false)
		},
		DeleteFunc: func(object interface{}) {
			c.enqueue(runCtx, events, object, true)
		},
	})
	if err != nil {
		return fmt.Errorf("watch OctobaConfig resources: %w", err)
	}

	factory.Start(runCtx.Done())
	if !cache.WaitForCacheSync(runCtx.Done(), informer.HasSynced) {
		if err := runCtx.Err(); err != nil {
			return err
		}
		return fmt.Errorf("sync OctobaConfig informer")
	}
	if err := c.watchConfigMaps(runCtx, configMapEvents); err != nil {
		return err
	}

	for {
		select {
		case <-ctx.Done():
			return nil
		case err := <-c.Closed:
			return fmt.Errorf("controller: NATS connection closed: %w", err)
		case event := <-c.Connection:
			if !event.connected {
				service.StopAll()
				continue
			}
			c.reconcileAll(ctx, cluster, reconciler, service)
		case configMap := <-configMapEvents:
			if configMap == nil {
				continue
			}
			if configMap.Name == bootstrap.ConfigMapName {
				previous := cluster
				updated, err := c.loadCluster(ctx)
				if err != nil {
					c.logf("controller: reload cluster config: %v", err)
					continue
				}
				cluster = updated
				reconciler.Cluster = updated
				if dispatchSettingsChanged(previous, updated) {
					service.Reload(updated)
				}
				c.stopRemovedNamespaces(ctx, previous.RepoNamespaces, updated.RepoNamespaces, reconciler, service)
				c.reconcileAll(ctx, cluster, reconciler, service)
				continue
			}
			if err := c.reconcileWebhooks(ctx, cluster, stream); err != nil {
				c.logf("controller: reconcile webhooks: %v", err)
			}
		case event := <-events:
			c.applyConfigEvent(ctx, cluster, event, reconciler, service)
		}
	}
}

func (c *Controller) applyConfigEvent(
	ctx context.Context,
	cluster *apply.ClusterConfig,
	event configEvent,
	reconciler *Reconciler,
	service *DispatchService,
) {
	cfg := event.config
	if cfg == nil {
		return
	}
	if !namespaceAllowed(cfg.Namespace, cluster.RepoNamespaces) {
		service.Stop(dispatchKey(cfg))
		return
	}
	if event.deleted || cfg.DeletionTimestamp != nil {
		service.Stop(dispatchKey(cfg))
	}
	if event.deleted && cfg.DeletionTimestamp == nil {
		return
	}
	if err := reconciler.Reconcile(ctx, cfg); err != nil {
		c.logf("controller: reconcile %s/%s: %v", cfg.Namespace, cfg.Name, err)
		return
	}
	service.Sync(ctx, cfg)
}

func (c *Controller) reconcileAll(
	ctx context.Context,
	cluster *apply.ClusterConfig,
	reconciler *Reconciler,
	service *DispatchService,
) {
	configs, err := c.listConfigs(ctx, cluster.RepoNamespaces)
	if err != nil {
		c.logf("controller: list configs: %v", err)
	}
	for _, cfg := range configs {
		if err := reconciler.Reconcile(ctx, cfg); err != nil {
			c.logf("controller: reconcile %s/%s: %v", cfg.Namespace, cfg.Name, err)
			continue
		}
		service.Sync(ctx, cfg)
	}
}

func (c *Controller) stopRemovedNamespaces(
	ctx context.Context,
	previous []string,
	current []string,
	reconciler *Reconciler,
	service *DispatchService,
) {
	configs, err := c.listConfigs(ctx, removedNamespaces(previous, current))
	if err != nil {
		c.logf("controller: list configs in removed namespaces: %v", err)
	}
	for _, cfg := range configs {
		if cfg == nil {
			continue
		}
		service.Stop(dispatchKey(cfg))
		if cfg.DeletionTimestamp != nil {
			continue
		}
		cfg.Status.ObservedGeneration = cfg.Generation
		cfg.Status.Conditions = []apply.OctobaCondition{
			newReadyCondition(
				cfg,
				ReasonNamespaceNotAllowed,
				fmt.Sprintf(
					"namespace %q is not in repoNamespaces %v",
					cfg.Namespace,
					current,
				),
			),
		}
		if err := reconciler.updateStatus(ctx, cfg); err != nil {
			c.logf("controller: update status of %s/%s after namespace left: %v", cfg.Namespace, cfg.Name, err)
		}
	}
}

// Reconcile lists every config once and reconciles it. When configs are given,
// it reconciles only those whose namespace is in repoNamespaces.
func (c *Controller) Reconcile(ctx context.Context, configs ...*apply.OctobaConfig) error {
	if c.Kubernetes == nil {
		return fmt.Errorf("reconcile controller: Kubernetes client is nil")
	}
	if c.Dynamic == nil {
		return fmt.Errorf("reconcile controller: dynamic client is nil")
	}
	if c.Namespace == "" {
		return fmt.Errorf("reconcile controller: namespace is required")
	}

	cluster, err := c.loadCluster(ctx)
	if err != nil {
		return err
	}
	var failures []error
	if err := c.reconcileWebhooks(ctx, cluster, c.Stream); err != nil {
		failures = append(failures, err)
	}
	if len(configs) == 0 {
		configs, err = c.listConfigs(ctx, cluster.RepoNamespaces)
		if err != nil {
			failures = append(failures, err)
		}
	}
	service := c.Dispatch
	if service == nil || service.Messages == nil {
		service = c.newDispatchService(cluster)
		c.Dispatch = service
	}
	reconciler := c.newReconciler(cluster)
	for _, cfg := range configs {
		if cfg != nil && !namespaceAllowed(cfg.Namespace, cluster.RepoNamespaces) {
			continue
		}
		if err := reconciler.Reconcile(ctx, cfg); err != nil {
			failures = append(failures, err)
			continue
		}
		service.Sync(ctx, cfg)
	}
	return errors.Join(failures...)
}

func (c *Controller) newReconciler(cluster *apply.ClusterConfig) *Reconciler {
	consumers := c.Consumers
	if consumers == nil {
		if value, ok := c.Stream.(ConsumerClient); ok {
			consumers = value
		}
	}
	reconciler := &Reconciler{
		Resources:    apply.NewKubernetesResourceStore(c.Kubernetes, c.Dynamic),
		Cluster:      cluster,
		Secrets:      &KubernetesSecretReader{Client: c.Kubernetes},
		Status:       &KubernetesStatusStore{Dynamic: c.Dynamic},
		CRDs:         &KubernetesCRDChecker{Dynamic: c.Dynamic},
		Stream:       c.Stream,
		Consumers:    consumers,
		Leases:       c.Leases,
		LeaseOptions: c.LeaseOptions,
		Configs:      apply.NewOctobaConfigStore(c.Dynamic),
		Dynamic:      c.Dynamic,
		Dispatch:     c.Dispatch,
	}
	if reconciler.Leases == nil {
		reconciler.Leases = c.Kubernetes.CoordinationV1().Leases(c.Namespace)
	}
	return reconciler
}

func (c *Controller) openStream(
	ctx context.Context,
	cluster *apply.ClusterConfig,
) (apply.StreamClient, ConsumerClient, MessageStream, func(), error) {
	if c.Stream != nil {
		consumers := c.Consumers
		if consumers == nil {
			if value, ok := c.Stream.(ConsumerClient); ok {
				consumers = value
			}
		}
		messages := c.Messages
		return c.Stream, consumers, messages, func() {}, nil
	}

	connection, secret, err := bootstrap.Load(
		ctx,
		c.Kubernetes.CoreV1().Secrets(c.Namespace),
		cluster.NATS.URL,
		cluster.NATS.Secret,
	)
	if err != nil {
		return nil, nil, nil, nil, fmt.Errorf("controller: %w", err)
	}
	conn, jetstream, err := bootstrap.ConnectJetStreamWhenReady(
		ctx,
		connection,
		secret,
		"octoba-controller",
		func(format string, values ...any) {
			c.logf("controller: "+format, values...)
		},
	)
	if err != nil {
		return nil, nil, nil, nil, fmt.Errorf("controller: %w", err)
	}
	reconnected := make(chan connectionEvent, 2)
	closed := make(chan error, 1)
	c.watchConnection(conn, reconnected, closed)
	c.Connection = reconnected
	c.Closed = closed
	stream := &natsStream{conn: conn, jetstream: jetstream}
	client := &natsStreamClient{natsStream: stream}
	return client, stream, stream, stream.Close, nil
}

func (c *Controller) watchConnection(
	conn *nats.Conn,
	events chan connectionEvent,
	closed chan error,
) {
	notifier := newConnectionNotifier(events, conn.IsConnected)
	bootstrap.LogConnectionEvents(
		conn,
		func(format string, values ...any) {
			c.logf("controller: "+format, values...)
		},
		func(error) {
			notifier.notify()
		},
		func() {
			notifier.notify()
		},
		func(err error) {
			if closed == nil {
				return
			}
			select {
			case closed <- err:
			default:
			}
		},
	)
}

type connectionNotifier struct {
	mu        sync.Mutex
	events    chan connectionEvent
	connected func() bool
}

func newConnectionNotifier(events chan connectionEvent, connected func() bool) *connectionNotifier {
	return &connectionNotifier{events: events, connected: connected}
}

func (n *connectionNotifier) notify() {
	n.mu.Lock()
	defer n.mu.Unlock()
	event := connectionEvent{connected: n.connected()}
	// Keep only the latest state so a reconnect cannot be handled before its
	// disconnect when the controller is busy.
	select {
	case n.events <- event:
		return
	default:
	}
	select {
	case <-n.events:
	default:
	}
	select {
	case n.events <- event:
	default:
	}
}

func (c *Controller) loadCluster(ctx context.Context) (*apply.ClusterConfig, error) {
	return apply.LoadClusterConfig(
		ctx,
		c.Kubernetes.CoreV1().ConfigMaps(c.Namespace),
		c.Namespace,
	)
}

func (c *Controller) listConfigs(ctx context.Context, namespaces []string) ([]*apply.OctobaConfig, error) {
	var configs []*apply.OctobaConfig
	var failures []error
	for _, namespace := range uniqueNamespaces(namespaces) {
		list, err := c.Dynamic.Resource(octobaConfigResource).Namespace(namespace).List(ctx, metav1.ListOptions{})
		if err != nil {
			failures = append(failures, fmt.Errorf("list OctobaConfig resources in namespace %q: %w", namespace, err))
			continue
		}
		for index := range list.Items {
			cfg, err := octobaConfigFromObject(&list.Items[index])
			if err != nil {
				failures = append(failures, err)
				continue
			}
			configs = append(configs, cfg)
		}
	}
	return configs, errors.Join(failures...)
}

func (c *Controller) enqueue(
	ctx context.Context,
	events chan<- configEvent,
	object interface{},
	deleted bool,
) {
	if tombstone, ok := object.(cache.DeletedFinalStateUnknown); ok {
		object = tombstone.Obj
	}
	unstructuredObject, ok := object.(*unstructured.Unstructured)
	if !ok {
		return
	}
	cfg, err := octobaConfigFromObject(unstructuredObject)
	if err != nil {
		c.logf("controller: read OctobaConfig: %v", err)
		return
	}
	select {
	case events <- configEvent{config: cfg, deleted: deleted}:
	case <-ctx.Done():
	}
}

func (c *Controller) logf(format string, values ...interface{}) {
	if c.Logger != nil {
		c.Logger.Printf(format, values...)
	}
}

func (c *Controller) resyncPeriod() time.Duration {
	if c.ResyncPeriod > 0 {
		return c.ResyncPeriod
	}
	return DefaultResyncPeriod
}

func octobaConfigFromObject(object *unstructured.Unstructured) (*apply.OctobaConfig, error) {
	if object == nil {
		return nil, fmt.Errorf("read OctobaConfig: object is nil")
	}

	data, err := json.Marshal(object.Object)
	if err != nil {
		return nil, fmt.Errorf("read OctobaConfig %q: %w", object.GetName(), err)
	}
	cfg := &apply.OctobaConfig{}
	if err := json.Unmarshal(data, cfg); err != nil {
		return nil, fmt.Errorf("read OctobaConfig %q: %w", object.GetName(), err)
	}
	if cfg.APIVersion == "" {
		cfg.APIVersion = apply.OctobaConfigAPIVersion
	}
	if cfg.Kind == "" {
		cfg.Kind = apply.OctobaConfigKind
	}
	return cfg, nil
}

func namespaceAllowed(namespace string, namespaces []string) bool {
	namespace = strings.TrimSpace(namespace)
	if namespace == "" {
		return false
	}
	for _, allowed := range namespaces {
		if strings.TrimSpace(allowed) == namespace {
			return true
		}
	}
	return false
}

func removedNamespaces(previous []string, current []string) []string {
	allowed := make(map[string]struct{}, len(current))
	for _, namespace := range uniqueNamespaces(current) {
		allowed[namespace] = struct{}{}
	}
	removed := make([]string, 0, len(previous))
	for _, namespace := range uniqueNamespaces(previous) {
		if _, ok := allowed[namespace]; !ok {
			removed = append(removed, namespace)
		}
	}
	return removed
}

func uniqueNamespaces(namespaces []string) []string {
	seen := make(map[string]struct{}, len(namespaces))
	unique := make([]string, 0, len(namespaces))
	for _, namespace := range namespaces {
		namespace = strings.TrimSpace(namespace)
		if namespace == "" {
			continue
		}
		if _, ok := seen[namespace]; ok {
			continue
		}
		seen[namespace] = struct{}{}
		unique = append(unique, namespace)
	}
	sort.Strings(unique)
	return unique
}

// NamespaceFromEnvironment returns the controller namespace from POD_NAMESPACE,
// falling back to the mounted ServiceAccount namespace file.
func NamespaceFromEnvironment(getenv func(string) string) (string, error) {
	if getenv == nil {
		getenv = os.Getenv
	}
	if value := strings.TrimSpace(getenv(EnvNamespace)); value != "" {
		return value, nil
	}

	data, err := os.ReadFile(namespaceFile)
	if err != nil {
		return "", fmt.Errorf("%s: cannot determine namespace: %w", EnvNamespace, err)
	}
	namespace := strings.TrimSpace(string(data))
	if namespace == "" {
		return "", fmt.Errorf("%s: cannot determine namespace", EnvNamespace)
	}
	return namespace, nil
}
