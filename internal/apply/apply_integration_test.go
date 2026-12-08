//go:build integration

package apply

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"sort"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/nats-io/nats.go"
	"github.com/zon/octoba/internal/bootstrap"
	"github.com/zon/octoba/internal/config"
	"github.com/zon/octoba/internal/repository"
	"go.yaml.in/yaml/v3"
	corev1 "k8s.io/api/core/v1"
	rbacv1 "k8s.io/api/rbac/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime/schema"
	"k8s.io/client-go/dynamic"
	"k8s.io/client-go/kubernetes"
	"sigs.k8s.io/controller-runtime/pkg/envtest"
)

var (
	applyIntegrationClient  kubernetes.Interface
	applyIntegrationDynamic dynamic.Interface
	applyIntegrationNames   atomic.Uint64
)

const workflowTemplateCRD = `apiVersion: apiextensions.k8s.io/v1
kind: CustomResourceDefinition
metadata:
  name: workflowtemplates.argoproj.io
spec:
  group: argoproj.io
  names:
    kind: WorkflowTemplate
    listKind: WorkflowTemplateList
    plural: workflowtemplates
    singular: workflowtemplate
  scope: Namespaced
  versions:
    - name: v1alpha1
      served: true
      storage: true
      schema:
        openAPIV3Schema:
          type: object
          x-kubernetes-preserve-unknown-fields: true
`

func TestMain(m *testing.M) {
	crdDir, err := os.MkdirTemp("", "octoba-apply-crds-")
	if err != nil {
		fmt.Fprintf(os.Stderr, "create CRD directory: %v\n", err)
		os.Exit(1)
	}
	if err := os.WriteFile(filepath.Join(crdDir, "workflowtemplates.argoproj.io.yaml"), []byte(workflowTemplateCRD), 0o600); err != nil {
		fmt.Fprintf(os.Stderr, "write WorkflowTemplate CRD: %v\n", err)
		_ = os.RemoveAll(crdDir)
		os.Exit(1)
	}

	testEnv := &envtest.Environment{
		CRDDirectoryPaths:     []string{crdDir},
		ErrorIfCRDPathMissing: true,
	}
	config, err := testEnv.Start()
	if err != nil {
		fmt.Fprintf(os.Stderr, "start envtest: %v\nSet KUBEBUILDER_ASSETS to the envtest binaries.\n", err)
		_ = os.RemoveAll(crdDir)
		os.Exit(1)
	}

	applyIntegrationClient, err = kubernetes.NewForConfig(config)
	if err != nil {
		fmt.Fprintf(os.Stderr, "create Kubernetes client: %v\n", err)
		_ = testEnv.Stop()
		_ = os.RemoveAll(crdDir)
		os.Exit(1)
	}
	applyIntegrationDynamic, err = dynamic.NewForConfig(config)
	if err != nil {
		fmt.Fprintf(os.Stderr, "create dynamic Kubernetes client: %v\n", err)
		_ = testEnv.Stop()
		_ = os.RemoveAll(crdDir)
		os.Exit(1)
	}

	code := m.Run()

	if err := testEnv.Stop(); err != nil {
		fmt.Fprintf(os.Stderr, "stop envtest: %v\n", err)
	}
	_ = os.RemoveAll(crdDir)
	os.Exit(code)
}

func TestApplyIntegration(t *testing.T) {
	t.Run("applies updates and deletes", func(t *testing.T) {
		env := newApplyIntegrationEnv(t)
		writeApplyIntegrationConfig(t, env.root, env.octobaNamespace, env.workflowNamespace, `
  orders.created:
    name: orders-created
    command: [run]
  orders.removed:
    name: orders-removed
    command: [run]
`)
		set := env.loadSet(t)

		if err := ApplyConfigSet(context.Background(), env.inputs(set), env.runtime()); err != nil {
			t.Fatalf("first ApplyConfigSet() error = %v", err)
		}

		firstEvents := env.events.snapshot()
		assertApplyIntegrationStreamFirst(t, firstEvents)
		assertApplyIntegrationEvents(t, firstEvents, []string{
			"create/" + WorkflowTemplateKind + "/" + env.workflowNamespace + "/orders-created",
			"create/" + WorkflowTemplateKind + "/" + env.workflowNamespace + "/orders-removed",
			"create/" + ConfigMapKind + "/" + env.workflowNamespace + "/orders-created-work",
			"create/" + ConfigMapKind + "/" + env.workflowNamespace + "/orders-removed-work",
			"create/" + ConfigMapKind + "/" + env.octobaNamespace + "/" + RenderDispatcherConfigMapName(env.identity.Identifier, "config"),
		})

		existing := env.existing(t)
		assertApplyIntegrationLabels(t, existing, env.identity, "config")
		assertApplyIntegrationWorkflowTemplate(t, existing, "orders-created")
		assertApplyIntegrationKeys(t, existing, []string{
			"ConfigMap/" + env.octobaNamespace + "/" + RenderDispatcherConfigMapName(env.identity.Identifier, "config"),
			"ConfigMap/" + env.workflowNamespace + "/orders-created-work",
			"ConfigMap/" + env.workflowNamespace + "/orders-removed-work",
			"WorkflowTemplate/" + env.workflowNamespace + "/orders-created",
			"WorkflowTemplate/" + env.workflowNamespace + "/orders-removed",
		})
		assertApplyIntegrationSubjects(t, env.stream.config.Subjects, []string{
			"orders.existing",
			"orders.created",
			"orders.removed",
		})

		writeApplyIntegrationConfig(t, env.root, env.octobaNamespace, env.workflowNamespace, `
  orders.created:
    name: orders-created
    command: [run, updated]
`)
		env.events.reset()
		set = env.loadSet(t)

		if err := ApplyConfigSet(context.Background(), env.inputs(set), env.runtime()); err != nil {
			t.Fatalf("second ApplyConfigSet() error = %v", err)
		}

		secondEvents := env.events.snapshot()
		assertApplyIntegrationEvents(t, secondEvents, []string{
			"update/" + WorkflowTemplateKind + "/" + env.workflowNamespace + "/orders-created",
			"update/" + ConfigMapKind + "/" + env.workflowNamespace + "/orders-created-work",
			"update/" + ConfigMapKind + "/" + env.octobaNamespace + "/" + RenderDispatcherConfigMapName(env.identity.Identifier, "config"),
			"delete/" + WorkflowTemplateKind + "/" + env.workflowNamespace + "/orders-removed",
			"delete/" + ConfigMapKind + "/" + env.workflowNamespace + "/orders-removed-work",
		})

		existing = env.existing(t)
		assertApplyIntegrationLabels(t, existing, env.identity, "config")
		assertApplyIntegrationKeys(t, existing, []string{
			"ConfigMap/" + env.octobaNamespace + "/" + RenderDispatcherConfigMapName(env.identity.Identifier, "config"),
			"ConfigMap/" + env.workflowNamespace + "/orders-created-work",
			"WorkflowTemplate/" + env.workflowNamespace + "/orders-created",
		})
		assertApplyIntegrationWorkCommand(t, env.workflowNamespace, "orders-created-work", []string{"run", "updated"})
		assertApplyIntegrationSubjects(t, env.stream.config.Subjects, []string{
			"orders.existing",
			"orders.created",
			"orders.removed",
		})

		subjects := append([]string(nil), env.stream.config.Subjects...)
		env.events.reset()
		configs := &applyIntegrationDeleteConfigs{objects: map[string]bool{
			env.workflowNamespace + "/" + env.identity.Identifier: true,
		}}
		if err := DeleteConfigSet(
			context.Background(),
			DeleteInputs{Set: set, Identity: env.identity},
			DeleteRuntime{Configs: configs},
		); err != nil {
			t.Fatalf("DeleteConfigSet() error = %v", err)
		}

		deleteEvents := env.events.snapshot()
		if len(configs.deleted) != 1 || configs.deleted[0] != env.workflowNamespace+"/"+env.identity.Identifier {
			t.Errorf("deleted configs = %v, want the repository OctobaConfig", configs.deleted)
		}

		existing = env.existing(t)
		if _, err := applyIntegrationClient.CoreV1().ConfigMaps(env.octobaNamespace).Get(context.Background(), bootstrap.ConfigMapName, metav1.GetOptions{}); err != nil {
			t.Errorf("cluster ConfigMap was deleted: %v", err)
		}
		if _, err := applyIntegrationClient.CoreV1().Secrets(env.octobaNamespace).Get(context.Background(), env.secret.Name, metav1.GetOptions{}); err != nil {
			t.Errorf("source Secret was deleted: %v", err)
		}
		if _, err := applyIntegrationClient.CoreV1().Secrets(env.workflowNamespace).Get(context.Background(), NATSSecretName, metav1.GetOptions{}); err != nil {
			t.Errorf("repo NATS Secret was deleted: %v", err)
		}
		for _, name := range []string{bootstrap.RoleBindingName, bootstrap.WorkflowClusterRoleName} {
			if _, err := applyIntegrationClient.RbacV1().RoleBindings(env.workflowNamespace).Get(context.Background(), name, metav1.GetOptions{}); err != nil {
				t.Errorf("chart RoleBinding %q was deleted: %v", name, err)
			}
		}
		if len(existing.WorkflowTemplates) == 0 {
			t.Error("delete removed generated WorkflowTemplates instead of leaving Kubernetes garbage collection")
		}
		if !reflect.DeepEqual(env.stream.config.Subjects, subjects) {
			t.Errorf("stream subjects after delete = %v, want unchanged %v", env.stream.config.Subjects, subjects)
		}
		if containsApplyIntegrationEvent(deleteEvents, "stream/update") {
			t.Errorf("delete updated the stream: %v", deleteEvents)
		}
	})

	t.Run("missing repo NATS Secret", func(t *testing.T) {
		env := newApplyIntegrationEnv(t)
		writeApplyIntegrationConfig(t, env.root, env.octobaNamespace, env.workflowNamespace, `
  orders.created:
    name: orders-created
    command: [run]
`)
		if err := applyIntegrationClient.CoreV1().Secrets(env.workflowNamespace).Delete(
			context.Background(),
			NATSSecretName,
			metav1.DeleteOptions{},
		); err != nil {
			t.Fatalf("delete repo NATS Secret: %v", err)
		}
		set := env.loadSet(t)

		err := ApplyConfigSet(context.Background(), env.inputs(set), env.runtime())
		if err == nil {
			t.Fatal("ApplyConfigSet() error = nil, want a missing Secret error")
		}
		for _, part := range []string{env.workflowNamespace, NATSSecretName} {
			if !strings.Contains(err.Error(), part) {
				t.Errorf("error = %q, want it to contain %q", err, part)
			}
		}
		if writes := applyIntegrationResourceEvents(env.events.snapshot()); len(writes) != 0 {
			t.Errorf("missing Secret apply wrote resources: %v", writes)
		}
	})

	t.Run("name conflicts", func(t *testing.T) {
		tests := []struct {
			name         string
			kind         string
			resourceName string
			labels       func(repository.Identity) map[string]string
			wantErr      []string
		}{
			{
				name:         "different part-of label",
				kind:         WorkflowTemplateKind,
				resourceName: "orders-created",
				labels: func(repository.Identity) map[string]string {
					return map[string]string{
						ManagedByLabel: managedByValue,
						PartOfLabel:    "another-repository",
						InstanceLabel:  "orders",
					}
				},
				wantErr: []string{"WorkflowTemplate", "orders-created", "another-repository"},
			},
			{
				name:         "missing instance label",
				kind:         ConfigMapKind,
				resourceName: "orders-created-work",
				labels: func(identity repository.Identity) map[string]string {
					return map[string]string{
						ManagedByLabel: managedByValue,
						PartOfLabel:    identity.Identifier,
					}
				},
				wantErr: []string{"ConfigMap", "orders-created-work"},
			},
		}

		for _, tt := range tests {
			t.Run(tt.name, func(t *testing.T) {
				env := newApplyIntegrationEnv(t)
				writeApplyIntegrationConfig(t, env.root, env.octobaNamespace, env.workflowNamespace, `
  orders.created:
    name: orders-created
    command: [run]
`)
				conflict := seedApplyIntegrationConflict(
					t,
					tt.kind,
					env.workflowNamespace,
					tt.resourceName,
					tt.labels(env.identity),
				)
				set := env.loadSet(t)

				err := ApplyConfigSet(context.Background(), env.inputs(set), env.runtime())
				if err == nil {
					t.Fatal("ApplyConfigSet() error = nil, want a name conflict")
				}
				for _, part := range tt.wantErr {
					if !strings.Contains(err.Error(), part) {
						t.Errorf("error = %q, want it to contain %q", err, part)
					}
				}
				if writes := applyIntegrationResourceEvents(env.events.snapshot()); len(writes) != 0 {
					t.Errorf("conflicting apply wrote resources: %v", writes)
				}
				assertApplyIntegrationConflictUnchanged(t, conflict)
			})
		}
	})
}

type applyIntegrationEnv struct {
	root              string
	octobaNamespace   string
	workflowNamespace string
	identity          repository.Identity
	cluster           *ClusterConfig
	secret            *corev1.Secret
	events            *applyIntegrationEvents
	store             *applyIntegrationStore
	stream            *applyIntegrationStream
	leases            *applyIntegrationLeases
}

type applyIntegrationLeases struct {
	client    kubernetes.Interface
	namespace string
}

func newApplyIntegrationEnv(t *testing.T) *applyIntegrationEnv {
	t.Helper()

	ctx := context.Background()
	octobaNamespace := createApplyIntegrationNamespace(t)
	workflowNamespace := createApplyIntegrationNamespace(t)
	cluster := createApplyIntegrationCluster(t, octobaNamespace)
	secret := createApplyIntegrationSecret(t, octobaNamespace)
	createApplyIntegrationNATSSecret(t, workflowNamespace)
	createApplyIntegrationAccess(t, workflowNamespace)
	identifier := applyIntegrationName("repo")
	identity := repository.Identity{
		Identifier: identifier,
		Annotation: "github.com/zon/" + identifier,
	}

	events := &applyIntegrationEvents{}
	store := &applyIntegrationStore{
		ResourceStore: NewKubernetesResourceStore(applyIntegrationClient, applyIntegrationDynamic),
		events:        events,
	}
	stream := &applyIntegrationStream{
		config:  nats.StreamConfig{Name: cluster.NATS.Stream, Subjects: []string{"orders.existing"}},
		created: time.Date(2026, 12, 2, 12, 0, 0, 0, time.UTC),
		lastSeq: 100,
		events:  events,
	}

	if _, err := applyIntegrationClient.CoreV1().Namespaces().Get(ctx, octobaNamespace, metav1.GetOptions{}); err != nil {
		t.Fatalf("get Octoba namespace: %v", err)
	}

	return &applyIntegrationEnv{
		root:              t.TempDir(),
		octobaNamespace:   octobaNamespace,
		workflowNamespace: workflowNamespace,
		identity:          identity,
		cluster:           cluster,
		secret:            secret,
		events:            events,
		store:             store,
		stream:            stream,
		leases: &applyIntegrationLeases{
			client:    applyIntegrationClient,
			namespace: octobaNamespace,
		},
	}
}

func (e *applyIntegrationEnv) loadSet(t *testing.T) *config.Set {
	t.Helper()

	ttl, err := e.cluster.WorkflowTTL()
	if err != nil {
		t.Fatalf("WorkflowTTL() error = %v", err)
	}
	set, err := config.Load(e.root, config.WithWorkflowTTL(ttl))
	if err != nil {
		t.Fatalf("config.Load() error = %v", err)
	}
	return set
}

func (e *applyIntegrationEnv) inputs(set *config.Set) ApplyInputs {
	return ApplyInputs{
		Set:      set,
		Identity: e.identity,
		Cluster:  e.cluster,
		Secret:   e.secret,
	}
}

func (e *applyIntegrationEnv) runtime() ApplyRuntime {
	return ApplyRuntime{
		Resources:    e.store,
		Stream:       e.stream,
		Leases:       e.leases.client.CoordinationV1().Leases(e.leases.namespace),
		LeaseOptions: StreamLeaseOptions{Holder: e.identity.Identifier, Wait: time.Second, PollInterval: 10 * time.Millisecond},
	}
}

func (e *applyIntegrationEnv) existing(t *testing.T) ExistingResources {
	t.Helper()

	existing, err := e.store.ListExisting(context.Background(), []string{e.octobaNamespace, e.workflowNamespace})
	if err != nil {
		t.Fatalf("ListExisting() error = %v", err)
	}
	return existing
}

type applyIntegrationEvents struct {
	values []string
}

func (e *applyIntegrationEvents) add(value string) {
	e.values = append(e.values, value)
}

func (e *applyIntegrationEvents) reset() {
	e.values = nil
}

func (e *applyIntegrationEvents) snapshot() []string {
	return append([]string(nil), e.values...)
}

type applyIntegrationStore struct {
	ResourceStore
	events *applyIntegrationEvents
}

func (s *applyIntegrationStore) Create(ctx context.Context, resource Resource) error {
	if err := s.ResourceStore.Create(ctx, resource); err != nil {
		return err
	}
	s.events.add("create/" + resource.Kind + "/" + resource.Namespace + "/" + resource.Name)
	return nil
}

func (s *applyIntegrationStore) Update(ctx context.Context, resource Resource) error {
	if err := s.ResourceStore.Update(ctx, resource); err != nil {
		return err
	}
	s.events.add("update/" + resource.Kind + "/" + resource.Namespace + "/" + resource.Name)
	return nil
}

func (s *applyIntegrationStore) Delete(ctx context.Context, resource Resource) error {
	if err := s.ResourceStore.Delete(ctx, resource); err != nil {
		return err
	}
	s.events.add("delete/" + resource.Kind + "/" + resource.Namespace + "/" + resource.Name)
	return nil
}

type applyIntegrationStream struct {
	config  nats.StreamConfig
	created time.Time
	lastSeq uint64
	events  *applyIntegrationEvents
}

func (s *applyIntegrationStream) StreamInfo(string) (*nats.StreamInfo, error) {
	s.events.add("stream/info")
	return s.info(), nil
}

func (s *applyIntegrationStream) UpdateStream(config *nats.StreamConfig, options ...nats.JSOpt) (*nats.StreamInfo, error) {
	s.events.add("stream/update")
	s.config = *config
	return s.info(), nil
}

func (s *applyIntegrationStream) info() *nats.StreamInfo {
	return &nats.StreamInfo{
		Config:  s.config,
		Created: s.created,
		State:   nats.StreamState{LastSeq: s.lastSeq},
	}
}

type applyIntegrationConsumers struct {
	events *applyIntegrationEvents
}

func (c *applyIntegrationConsumers) DeleteConsumer(stream, consumer string, options ...nats.JSOpt) error {
	c.events.add("consumer/delete/" + consumer)
	return nil
}

type applyIntegrationConflict struct {
	key             resourceKey
	labels          map[string]string
	resourceVersion string
}

func createApplyIntegrationNamespace(t *testing.T) string {
	t.Helper()

	name := applyIntegrationName("namespace")
	if _, err := applyIntegrationClient.CoreV1().Namespaces().Create(context.Background(), &corev1.Namespace{
		ObjectMeta: metav1.ObjectMeta{Name: name},
	}, metav1.CreateOptions{}); err != nil {
		t.Fatalf("create namespace %q: %v", name, err)
	}
	t.Cleanup(func() {
		_ = applyIntegrationClient.CoreV1().Namespaces().Delete(context.Background(), name, metav1.DeleteOptions{})
	})
	return name
}

func createApplyIntegrationCluster(t *testing.T, namespace string) *ClusterConfig {
	t.Helper()

	const data = `
nats:
  url: nats://nats.octoba.svc:4222
  secret: nats
  auth: token
  tls: false
  stream: octoba
limits:
  natsPayload: 1Mi
  dispatchAttempts: 5
  dispatchTimeout: 1h
  workflowTTL: 48h
`
	if _, err := applyIntegrationClient.CoreV1().ConfigMaps(namespace).Create(context.Background(), &corev1.ConfigMap{
		ObjectMeta: metav1.ObjectMeta{Name: bootstrap.ConfigMapName, Namespace: namespace},
		Data:       map[string]string{bootstrap.ConfigMapKey: data},
	}, metav1.CreateOptions{}); err != nil {
		t.Fatalf("create cluster ConfigMap: %v", err)
	}

	cluster, err := LoadClusterConfig(context.Background(), applyIntegrationClient, namespace)
	if err != nil {
		t.Fatalf("LoadClusterConfig() error = %v", err)
	}
	return cluster
}

func createApplyIntegrationSecret(t *testing.T, namespace string) *corev1.Secret {
	t.Helper()

	secret, err := applyIntegrationClient.CoreV1().Secrets(namespace).Create(context.Background(), &corev1.Secret{
		ObjectMeta: metav1.ObjectMeta{Name: "nats", Namespace: namespace},
		Data:       map[string][]byte{"token": []byte("secret")},
	}, metav1.CreateOptions{})
	if err != nil {
		t.Fatalf("create source Secret: %v", err)
	}
	return secret
}

func createApplyIntegrationNATSSecret(t *testing.T, namespace string) *corev1.Secret {
	t.Helper()

	secret, err := applyIntegrationClient.CoreV1().Secrets(namespace).Create(context.Background(), &corev1.Secret{
		ObjectMeta: metav1.ObjectMeta{Name: NATSSecretName, Namespace: namespace},
		Data:       map[string][]byte{"token": []byte("secret")},
	}, metav1.CreateOptions{})
	if err != nil {
		t.Fatalf("create repo NATS Secret: %v", err)
	}
	return secret
}

func createApplyIntegrationAccess(t *testing.T, namespace string) {
	t.Helper()

	labels := map[string]string{ManagedByLabel: "Helm"}
	for _, name := range []string{bootstrap.RoleBindingName, bootstrap.WorkflowClusterRoleName} {
		_, err := applyIntegrationClient.RbacV1().RoleBindings(namespace).Create(context.Background(), &rbacv1.RoleBinding{
			ObjectMeta: metav1.ObjectMeta{Name: name, Namespace: namespace, Labels: labels},
		}, metav1.CreateOptions{})
		if err != nil {
			t.Fatalf("create %s RoleBinding: %v", name, err)
		}
	}
}

func writeApplyIntegrationConfig(t *testing.T, root, octobaNamespace, workflowNamespace, workflows string) {
	t.Helper()

	path := filepath.Join(root, ".octoba", "config.yaml")
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatalf("MkdirAll(%q) error = %v", filepath.Dir(path), err)
	}
	contents := fmt.Sprintf(`namespace: %s
octobaNamespace: %s
image:
  repository: ghcr.io/zon/work
  tag: 1.0.0
workflows:
%s`, workflowNamespace, octobaNamespace, workflows)
	if err := os.WriteFile(path, []byte(contents), 0o644); err != nil {
		t.Fatalf("WriteFile(%q) error = %v", path, err)
	}
}

func seedApplyIntegrationConflict(t *testing.T, kind, namespace, name string, labels map[string]string) applyIntegrationConflict {
	t.Helper()

	ctx := context.Background()
	switch kind {
	case WorkflowTemplateKind:
		template := &WorkflowTemplate{
			TypeMeta: metav1.TypeMeta{
				APIVersion: WorkflowTemplateAPIVersion,
				Kind:       WorkflowTemplateKind,
			},
			ObjectMeta: metav1.ObjectMeta{
				Name:      name,
				Namespace: namespace,
				Labels:    labels,
			},
		}
		object, err := workflowTemplateObject(template)
		if err != nil {
			t.Fatalf("encode conflicting WorkflowTemplate: %v", err)
		}
		created, err := applyIntegrationDynamic.Resource(workflowTemplateResource).Namespace(namespace).Create(ctx, object, metav1.CreateOptions{})
		if err != nil {
			t.Fatalf("create conflicting WorkflowTemplate: %v", err)
		}
		return applyIntegrationConflict{
			key:             resourceKey{kind: kind, namespace: namespace, name: name},
			labels:          created.GetLabels(),
			resourceVersion: created.GetResourceVersion(),
		}
	case ConfigMapKind:
		created, err := applyIntegrationClient.CoreV1().ConfigMaps(namespace).Create(ctx, &corev1.ConfigMap{
			ObjectMeta: metav1.ObjectMeta{Name: name, Namespace: namespace, Labels: labels},
		}, metav1.CreateOptions{})
		if err != nil {
			t.Fatalf("create conflicting ConfigMap: %v", err)
		}
		return applyIntegrationConflict{
			key:             resourceKey{kind: kind, namespace: namespace, name: name},
			labels:          created.Labels,
			resourceVersion: created.ResourceVersion,
		}
	default:
		t.Fatalf("unsupported conflict kind %q", kind)
		return applyIntegrationConflict{}
	}
}

func assertApplyIntegrationConflictUnchanged(t *testing.T, conflict applyIntegrationConflict) {
	t.Helper()

	labels, resourceVersion, err := applyIntegrationConflictState(conflict.key)
	if err != nil {
		t.Fatalf("get conflicting %s %q: %v", conflict.key.kind, conflict.key.name, err)
	}
	if !reflect.DeepEqual(labels, conflict.labels) {
		t.Errorf("conflicting %s labels = %v, want unchanged %v", conflict.key.kind, labels, conflict.labels)
	}
	if resourceVersion != conflict.resourceVersion {
		t.Errorf("conflicting %s resource version = %q, want unchanged %q", conflict.key.kind, resourceVersion, conflict.resourceVersion)
	}
}

func applyIntegrationConflictState(key resourceKey) (map[string]string, string, error) {
	ctx := context.Background()
	switch key.kind {
	case WorkflowTemplateKind:
		object, err := applyIntegrationDynamic.Resource(workflowTemplateResource).Namespace(key.namespace).Get(ctx, key.name, metav1.GetOptions{})
		if err != nil {
			return nil, "", err
		}
		return object.GetLabels(), object.GetResourceVersion(), nil
	case ConfigMapKind:
		configMap, err := applyIntegrationClient.CoreV1().ConfigMaps(key.namespace).Get(ctx, key.name, metav1.GetOptions{})
		if err != nil {
			return nil, "", err
		}
		return configMap.Labels, configMap.ResourceVersion, nil
	default:
		return nil, "", fmt.Errorf("unsupported conflict kind %q", key.kind)
	}
}

func assertApplyIntegrationLabels(t *testing.T, existing ExistingResources, identity repository.Identity, configName string) {
	t.Helper()

	for _, template := range existing.WorkflowTemplates {
		if !applyIntegrationManaged(template.Labels) {
			continue
		}
		assertApplyIntegrationIdentity(t, template.Labels, template.Annotations, identity, configName, "WorkflowTemplate "+template.Name)
	}
	for _, configMap := range existing.ConfigMaps {
		if !applyIntegrationManaged(configMap.Labels) {
			continue
		}
		assertApplyIntegrationIdentity(t, configMap.Labels, configMap.Annotations, identity, configName, "ConfigMap "+configMap.Name)
	}
	for _, roleBinding := range existing.RoleBindings {
		if !applyIntegrationManaged(roleBinding.Labels) {
			continue
		}
		assertApplyIntegrationIdentity(t, roleBinding.Labels, roleBinding.Annotations, identity, configName, "RoleBinding "+roleBinding.Name)
	}
	for _, secret := range existing.Secrets {
		if !applyIntegrationManaged(secret.Labels) {
			continue
		}
		assertApplyIntegrationIdentity(t, secret.Labels, secret.Annotations, identity, configName, "Secret "+secret.Name)
	}
}

func assertApplyIntegrationIdentity(
	t *testing.T,
	labels, annotations map[string]string,
	identity repository.Identity,
	configName, name string,
) {
	t.Helper()

	if got := labels[ManagedByLabel]; got != managedByValue {
		t.Errorf("%s managed-by label = %q, want %q", name, got, managedByValue)
	}
	if got := labels[PartOfLabel]; got != identity.Identifier {
		t.Errorf("%s part-of label = %q, want %q", name, got, identity.Identifier)
	}
	if got := labels[InstanceLabel]; got != configName {
		t.Errorf("%s instance label = %q, want %q", name, got, configName)
	}
	if got := annotations[RepositoryAnnotation]; got != identity.Annotation {
		t.Errorf("%s repository annotation = %q, want %q", name, got, identity.Annotation)
	}
}

func assertApplyIntegrationKeys(t *testing.T, existing ExistingResources, want []string) {
	t.Helper()

	got := applyIntegrationManagedKeys(existing)
	sort.Strings(want)
	if !reflect.DeepEqual(got, want) {
		t.Errorf("managed resources = %v, want %v", got, want)
	}
}

func applyIntegrationManagedKeys(existing ExistingResources) []string {
	keys := []string{}
	for _, template := range existing.WorkflowTemplates {
		if applyIntegrationManaged(template.Labels) {
			keys = append(keys, WorkflowTemplateKind+"/"+template.Namespace+"/"+template.Name)
		}
	}
	for _, configMap := range existing.ConfigMaps {
		if applyIntegrationManaged(configMap.Labels) {
			keys = append(keys, ConfigMapKind+"/"+configMap.Namespace+"/"+configMap.Name)
		}
	}
	for _, roleBinding := range existing.RoleBindings {
		if applyIntegrationManaged(roleBinding.Labels) {
			keys = append(keys, RoleBindingKind+"/"+roleBinding.Namespace+"/"+roleBinding.Name)
		}
	}
	for _, secret := range existing.Secrets {
		if applyIntegrationManaged(secret.Labels) {
			keys = append(keys, SecretKind+"/"+secret.Namespace+"/"+secret.Name)
		}
	}
	sort.Strings(keys)
	return keys
}

func applyIntegrationManaged(labels map[string]string) bool {
	return labels[ManagedByLabel] == managedByValue
}

func assertApplyIntegrationEvents(t *testing.T, events, want []string) {
	t.Helper()

	got := applyIntegrationResourceEvents(events)
	if !reflect.DeepEqual(got, want) {
		t.Errorf("resource events = %v, want %v\nall events: %v", got, want, events)
	}
}

func applyIntegrationResourceEvents(events []string) []string {
	resourceEvents := []string{}
	for _, event := range events {
		if strings.HasPrefix(event, "create/") ||
			strings.HasPrefix(event, "update/") ||
			strings.HasPrefix(event, "delete/") ||
			strings.HasPrefix(event, "consumer/") {
			resourceEvents = append(resourceEvents, event)
		}
	}
	return resourceEvents
}

func assertApplyIntegrationStreamFirst(t *testing.T, events []string) {
	t.Helper()

	streamUpdate := -1
	firstResource := -1
	for index, event := range events {
		if event == "stream/update" && streamUpdate < 0 {
			streamUpdate = index
		}
		if firstResource < 0 && len(applyIntegrationResourceEvents([]string{event})) > 0 {
			firstResource = index
		}
	}
	if streamUpdate < 0 {
		t.Fatalf("events contain no stream update: %v", events)
	}
	if firstResource >= 0 && streamUpdate > firstResource {
		t.Errorf("stream update at %d happens after the first resource event at %d: %v", streamUpdate, firstResource, events)
	}
}

func assertApplyIntegrationSubjects(t *testing.T, got, want []string) {
	t.Helper()

	if !reflect.DeepEqual(got, want) {
		t.Errorf("stream subjects = %v, want %v", got, want)
	}
}

func assertApplyIntegrationWorkflowTemplate(t *testing.T, existing ExistingResources, name string) {
	t.Helper()

	for _, template := range existing.WorkflowTemplates {
		if template.Name != name {
			continue
		}
		if len(template.Spec.Templates) != 1 {
			t.Fatalf("WorkflowTemplate %q has %d templates, want 1", name, len(template.Spec.Templates))
		}
		step := template.Spec.Templates[0]
		if step.Container == nil {
			t.Fatalf("WorkflowTemplate %q has no container", name)
		}
		if got := step.Container.Image; got != "ghcr.io/zon/work:1.0.0" {
			t.Errorf("WorkflowTemplate %q image = %q, want ghcr.io/zon/work:1.0.0", name, got)
		}
		if got := strings.Join(step.Container.Command, " "); got != "octoba work" {
			t.Errorf("WorkflowTemplate %q command = %q, want octoba work", name, got)
		}
		mounted := false
		for _, volume := range step.Volumes {
			if volume.Secret != nil && volume.Secret.SecretName == NATSSecretName {
				mounted = true
			}
		}
		if !mounted {
			t.Errorf("WorkflowTemplate %q does not mount the %q Secret", name, NATSSecretName)
		}
		return
	}
	t.Errorf("WorkflowTemplate %q not found", name)
}

func assertApplyIntegrationWorkCommand(t *testing.T, namespace, name string, want []string) {
	t.Helper()

	configMap, err := applyIntegrationClient.CoreV1().ConfigMaps(namespace).Get(context.Background(), name, metav1.GetOptions{})
	if err != nil {
		t.Fatalf("get work ConfigMap %q: %v", name, err)
	}
	var work WorkConfig
	if err := yaml.Unmarshal([]byte(configMap.Data[WorkConfigMapKey]), &work); err != nil {
		t.Fatalf("decode work ConfigMap %q: %v", name, err)
	}
	if !reflect.DeepEqual(work.Command, want) {
		t.Errorf("work command = %v, want %v", work.Command, want)
	}
}

func containsApplyIntegrationEvent(events []string, want string) bool {
	for _, event := range events {
		if event == want {
			return true
		}
	}
	return false
}

func applyIntegrationName(prefix string) string {
	return fmt.Sprintf("it-%s-%d", prefix, applyIntegrationNames.Add(1))
}

type applyIntegrationDeleteConfigs struct {
	objects map[string]bool
	deleted []string
}

func (f *applyIntegrationDeleteConfigs) Get(
	_ context.Context,
	namespace, name string,
) (*OctobaConfig, error) {
	key := namespace + "/" + name
	if !f.objects[key] {
		return nil, apierrors.NewNotFound(
			schema.GroupResource{Group: "octoba.io", Resource: "octobaconfigs"},
			name,
		)
	}
	return &OctobaConfig{ObjectMeta: metav1.ObjectMeta{Name: name, Namespace: namespace}}, nil
}

func (f *applyIntegrationDeleteConfigs) Delete(_ context.Context, namespace, name string) error {
	key := namespace + "/" + name
	if !f.objects[key] {
		return apierrors.NewNotFound(
			schema.GroupResource{Group: "octoba.io", Resource: "octobaconfigs"},
			name,
		)
	}
	delete(f.objects, key)
	f.deleted = append(f.deleted, key)
	return nil
}
