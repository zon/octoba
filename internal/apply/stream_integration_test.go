//go:build integration

package apply

import (
	"context"
	"reflect"
	"strings"
	"testing"
	"time"

	natsserver "github.com/nats-io/nats-server/v2/server"
	"github.com/nats-io/nats.go"
	"github.com/zon/octoba/internal/config"
	"github.com/zon/octoba/internal/repository"
	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	typedcoordv1 "k8s.io/client-go/kubernetes/typed/coordination/v1"
)

func TestStreamIntegrationAddsMissingSubjects(t *testing.T) {
	env := newStreamIntegrationEnv(t)
	env.addStream(t, "orders.existing")
	required := []string{"orders.existing", "orders.created", "orders.reviewed", "orders.failed"}

	if _, err := AddStreamSubjects(
		context.Background(),
		env.js,
		env.leases,
		env.octobaNamespace,
		env.stream,
		required,
		env.leaseOptions("apply", 5*time.Second),
	); err != nil {
		t.Fatalf("AddStreamSubjects() error = %v", err)
	}

	want := []string{"orders.existing", "orders.created", "orders.reviewed", "orders.failed"}
	if got := env.streamInfo(t).Config.Subjects; !reflect.DeepEqual(got, want) {
		t.Errorf("stream subjects = %v, want %v", got, want)
	}
	assertLeaseReleased(t, env.leases, StreamLeaseName(env.stream))

	if _, err := AddStreamSubjects(
		context.Background(),
		env.js,
		env.leases,
		env.octobaNamespace,
		env.stream,
		required,
		env.leaseOptions("apply", 5*time.Second),
	); err != nil {
		t.Fatalf("second AddStreamSubjects() error = %v", err)
	}
	if got := env.streamInfo(t).Config.Subjects; !reflect.DeepEqual(got, want) {
		t.Errorf("stream subjects after reapply = %v, want %v", got, want)
	}
}

func TestStreamIntegrationRejectsSubjectAnotherStreamCaptures(t *testing.T) {
	env := newStreamIntegrationEnv(t)
	env.addStream(t, "orders.existing")
	captured := applyIntegrationName("captured")
	if _, err := env.js.AddStream(&nats.StreamConfig{
		Name:     captured,
		Subjects: []string{"orders.created"},
	}); err != nil {
		t.Fatalf("add capturing stream %q: %v", captured, err)
	}
	writeApplyIntegrationConfig(t, env.root, env.octobaNamespace, env.workflowNamespace, `
  orders.created:
    name: orders-created
    command: [run]
`)
	set := env.loadSet(t)

	err := env.apply(set)
	if err == nil {
		t.Fatal("ApplyConfigSet() error = nil, want the stream rejection")
	}
	for _, part := range []string{env.stream, "orders.created"} {
		if !strings.Contains(err.Error(), part) {
			t.Errorf("error = %q, want it to contain %q", err, part)
		}
	}

	if got := env.streamInfo(t).Config.Subjects; !reflect.DeepEqual(got, []string{"orders.existing"}) {
		t.Errorf("stream subjects = %v, want the original list", got)
	}
	assertLeaseReleased(t, env.leases, StreamLeaseName(env.stream))

	existing, err := env.store.ListExisting(context.Background(), []string{env.octobaNamespace, env.workflowNamespace})
	if err != nil {
		t.Fatalf("ListExisting() error = %v", err)
	}
	if keys := applyIntegrationManagedKeys(existing); len(keys) != 0 {
		t.Errorf("resources after a rejected subject = %v, want none", keys)
	}
}

func TestStreamIntegrationWaitsForLease(t *testing.T) {
	env := newStreamIntegrationEnv(t)
	env.addStream(t, "orders.existing")
	leaseName := StreamLeaseName(env.stream)
	createHeldLease(t, env.leases, env.octobaNamespace, leaseName, "other", time.Minute)

	released := make(chan struct{})
	go func() {
		defer close(released)
		time.Sleep(50 * time.Millisecond)
		_ = env.leases.Delete(context.Background(), leaseName, metav1.DeleteOptions{})
	}()

	checking := &streamIntegrationLeaseCheckingStream{
		StreamClient: env.js,
		t:            t,
		leases:       env.leases,
		leaseName:    leaseName,
		holder:       "apply",
	}
	if _, err := AddStreamSubjects(
		context.Background(),
		checking,
		env.leases,
		env.octobaNamespace,
		env.stream,
		[]string{"orders.created"},
		env.leaseOptions("apply", 5*time.Second),
	); err != nil {
		t.Fatalf("AddStreamSubjects() error = %v", err)
	}
	<-released

	if !checking.infoHeld || !checking.updateHeld {
		t.Errorf("stream calls made outside the lease: info=%t update=%t", checking.infoHeld, checking.updateHeld)
	}
	want := []string{"orders.existing", "orders.created"}
	if got := env.streamInfo(t).Config.Subjects; !reflect.DeepEqual(got, want) {
		t.Errorf("stream subjects = %v, want %v", got, want)
	}
	assertLeaseReleased(t, env.leases, leaseName)
}

func TestStreamIntegrationLeaseTimeout(t *testing.T) {
	env := newStreamIntegrationEnv(t)
	env.addStream(t, "orders.existing")
	leaseName := StreamLeaseName(env.stream)
	createHeldLease(t, env.leases, env.octobaNamespace, leaseName, "other", time.Minute)

	_, err := AddStreamSubjects(
		context.Background(),
		env.js,
		env.leases,
		env.octobaNamespace,
		env.stream,
		[]string{"orders.created"},
		StreamLeaseOptions{
			Holder:       "apply",
			Duration:     time.Minute,
			Wait:         50 * time.Millisecond,
			PollInterval: 5 * time.Millisecond,
		},
	)
	if err == nil {
		t.Fatal("AddStreamSubjects() error = nil, want a lease timeout")
	}
	for _, part := range []string{leaseName, env.octobaNamespace, "not acquired"} {
		if !strings.Contains(err.Error(), part) {
			t.Errorf("error = %q, want it to contain %q", err, part)
		}
	}

	if got := env.streamInfo(t).Config.Subjects; !reflect.DeepEqual(got, []string{"orders.existing"}) {
		t.Errorf("stream subjects = %v, want the original list", got)
	}
	assertLeaseHeld(t, env.leases, leaseName, "other")
}

func TestStreamIntegrationActivationSequences(t *testing.T) {
	env := newStreamIntegrationEnv(t)
	env.addStream(t, "orders.existing")
	writeApplyIntegrationConfig(t, env.root, env.octobaNamespace, env.workflowNamespace, `
  orders.created:
    name: orders-created
    command: [run]
`)
	set := env.loadSet(t)
	if err := env.apply(set); err != nil {
		t.Fatalf("initial ApplyConfigSet() error = %v", err)
	}

	info := env.streamInfo(t)
	state := env.dispatcherState(t, set)
	workflow := set.Configs[0].Workflows["orders.created"].Name
	if state.Epoch != info.Created.UTC().Format(time.RFC3339) {
		t.Errorf("epoch = %q, want %q", state.Epoch, info.Created.UTC().Format(time.RFC3339))
	}
	if got, want := state.Sequences[workflow]["orders.created"], info.State.LastSeq+1; got != want {
		t.Errorf("first activation = %d, want %d", got, want)
	}

	env.publish(t, "orders.created")
	env.publish(t, "orders.created")
	if err := env.apply(set); err != nil {
		t.Fatalf("unchanged ApplyConfigSet() error = %v", err)
	}
	advanced := env.streamInfo(t)
	state = env.dispatcherState(t, set)
	if got := state.Sequences[workflow]["orders.created"]; got != 1 {
		t.Errorf("unchanged activation = %d, want 1", got)
	}
	if state.Epoch != advanced.Created.UTC().Format(time.RFC3339) {
		t.Errorf("epoch = %q, want unchanged %q", state.Epoch, advanced.Created.UTC().Format(time.RFC3339))
	}

	writeApplyIntegrationConfig(t, env.root, env.octobaNamespace, env.workflowNamespace, `
  orders.updated:
    name: orders-created
    command: [run]
`)
	changedSet := env.loadSet(t)
	if err := env.apply(changedSet); err != nil {
		t.Fatalf("changed ApplyConfigSet() error = %v", err)
	}
	changedInfo := env.streamInfo(t)
	changed := env.dispatcherState(t, changedSet)
	patterns := changed.Sequences[workflow]
	if got, want := patterns["orders.updated"], changedInfo.State.LastSeq+1; got != want {
		t.Errorf("changed activation = %d, want %d", got, want)
	}
	if _, ok := patterns["orders.created"]; ok {
		t.Errorf("old pattern still active: %v", patterns)
	}
}

func TestStreamIntegrationResetsSequencesOnStreamRecreation(t *testing.T) {
	env := newStreamIntegrationEnv(t)
	env.addStream(t, "orders.existing")
	env.publish(t, "orders.existing")
	env.publish(t, "orders.existing")
	writeApplyIntegrationConfig(t, env.root, env.octobaNamespace, env.workflowNamespace, `
  orders.created:
    name: orders-created
    command: [run]
`)
	set := env.loadSet(t)
	if err := env.apply(set); err != nil {
		t.Fatalf("ApplyConfigSet() error = %v", err)
	}

	oldInfo := env.streamInfo(t)
	workflow := set.Configs[0].Workflows["orders.created"].Name
	oldState := env.dispatcherState(t, set)
	if got, want := oldState.Sequences[workflow]["orders.created"], oldInfo.State.LastSeq+1; got != want {
		t.Fatalf("activation before recreation = %d, want %d", got, want)
	}

	recreated := env.recreateStream(t, "orders.existing")
	if recreated.Created.Equal(oldInfo.Created) {
		t.Fatalf("recreated stream creation time = %v, want a different time", recreated.Created)
	}
	if err := env.apply(set); err != nil {
		t.Fatalf("ApplyConfigSet() after recreation error = %v", err)
	}

	state := env.dispatcherState(t, set)
	if state.Epoch != recreated.Created.UTC().Format(time.RFC3339) {
		t.Errorf("epoch = %q, want %q", state.Epoch, recreated.Created.UTC().Format(time.RFC3339))
	}
	if got, want := state.Sequences[workflow]["orders.created"], recreated.State.LastSeq+1; got != want {
		t.Errorf("activation after recreation = %d, want %d", got, want)
	}
}

type streamIntegrationEnv struct {
	root              string
	octobaNamespace   string
	workflowNamespace string
	identity          repository.Identity
	cluster           *ClusterConfig
	secret            *corev1.Secret
	js                streamIntegrationJetStream
	stream            string
	leases            typedcoordv1.LeaseInterface
	store             ResourceStore
}

func newStreamIntegrationEnv(t *testing.T) *streamIntegrationEnv {
	t.Helper()

	connection := connectStreamIntegrationNATS(t, startStreamIntegrationNATS(t))
	jetstream, err := connection.JetStream()
	if err != nil {
		t.Fatalf("create JetStream client: %v", err)
	}

	octobaNamespace := createApplyIntegrationNamespace(t)
	workflowNamespace := createApplyIntegrationNamespace(t)
	cluster := createApplyIntegrationCluster(t, octobaNamespace)
	secret := createApplyIntegrationSecret(t, octobaNamespace)
	stream := applyIntegrationName("stream")
	cluster.NATS.Stream = stream
	identifier := applyIntegrationName("repo")

	return &streamIntegrationEnv{
		root:              t.TempDir(),
		octobaNamespace:   octobaNamespace,
		workflowNamespace: workflowNamespace,
		identity: repository.Identity{
			Identifier: identifier,
			Annotation: "github.com/zon/" + identifier,
		},
		cluster: cluster,
		secret:  secret,
		js:      streamIntegrationJetStream{JetStreamContext: jetstream},
		stream:  stream,
		leases:  applyIntegrationClient.CoordinationV1().Leases(octobaNamespace),
		store:   NewKubernetesResourceStore(applyIntegrationClient, applyIntegrationDynamic),
	}
}

func startStreamIntegrationNATS(t *testing.T) string {
	t.Helper()

	server, err := natsserver.NewServer(&natsserver.Options{
		Host:      "127.0.0.1",
		Port:      -1,
		JetStream: true,
		StoreDir:  t.TempDir(),
		NoLog:     true,
		NoSigs:    true,
	})
	if err != nil {
		t.Fatalf("create NATS server: %v", err)
	}
	go server.Start()
	if !server.ReadyForConnections(10 * time.Second) {
		server.Shutdown()
		t.Fatal("NATS server did not become ready")
	}
	t.Cleanup(server.Shutdown)
	return server.ClientURL()
}

func connectStreamIntegrationNATS(t *testing.T, url string) *nats.Conn {
	t.Helper()

	connection, err := nats.Connect(url)
	if err != nil {
		t.Fatalf("connect to NATS: %v", err)
	}
	t.Cleanup(connection.Close)
	return connection
}

func (e *streamIntegrationEnv) addStream(t *testing.T, subjects ...string) *nats.StreamInfo {
	t.Helper()

	info, err := e.js.AddStream(&nats.StreamConfig{Name: e.stream, Subjects: subjects})
	if err != nil {
		t.Fatalf("add stream %q: %v", e.stream, err)
	}
	return info
}

func (e *streamIntegrationEnv) streamInfo(t *testing.T) *nats.StreamInfo {
	t.Helper()

	info, err := e.js.StreamInfo(e.stream)
	if err != nil {
		t.Fatalf("get stream %q: %v", e.stream, err)
	}
	return info
}

func (e *streamIntegrationEnv) publish(t *testing.T, subject string) {
	t.Helper()

	if _, err := e.js.Publish(subject, []byte("payload")); err != nil {
		t.Fatalf("publish to %q: %v", subject, err)
	}
}

func (e *streamIntegrationEnv) recreateStream(t *testing.T, subjects ...string) *nats.StreamInfo {
	t.Helper()

	previous := e.streamInfo(t)
	previousEpoch := previous.Created.UTC().Format(time.RFC3339)
	if err := e.js.DeleteStream(e.stream); err != nil {
		t.Fatalf("delete stream %q: %v", e.stream, err)
	}
	for attempt := 0; attempt < 100; attempt++ {
		info := e.addStream(t, subjects...)
		if info.Created.UTC().Format(time.RFC3339) != previousEpoch {
			return info
		}
		if err := e.js.DeleteStream(e.stream); err != nil {
			t.Fatalf("delete stream %q: %v", e.stream, err)
		}
		time.Sleep(20 * time.Millisecond)
	}
	t.Fatal("stream creation time did not change after recreation")
	return nil
}

func (e *streamIntegrationEnv) loadSet(t *testing.T) *config.Set {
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

func (e *streamIntegrationEnv) apply(set *config.Set) error {
	return ApplyConfigSet(
		context.Background(),
		ApplyInputs{
			Set:             set,
			Identity:        e.identity,
			Cluster:         e.cluster,
			Secret:          e.secret,
			ImageRepository: "ghcr.io/zon/octoba",
			ImageTag:        "1.0.0",
		},
		ApplyRuntime{
			Resources:    e.store,
			Stream:       e.js,
			Leases:       e.leases,
			LeaseOptions: e.leaseOptions("apply", 5*time.Second),
		},
	)
}

func (e *streamIntegrationEnv) dispatcherState(t *testing.T, set *config.Set) DispatcherState {
	t.Helper()

	if len(set.Configs) != 1 {
		t.Fatalf("config set has %d configs, want 1", len(set.Configs))
	}
	name := RenderDispatcherConfigMapName(e.identity.Identifier, set.Configs[0].Name)
	configMap, err := applyIntegrationClient.CoreV1().ConfigMaps(e.octobaNamespace).Get(
		context.Background(),
		name,
		metav1.GetOptions{},
	)
	if err != nil {
		t.Fatalf("get dispatcher ConfigMap %q: %v", name, err)
	}
	state, err := ReadDispatcherState(configMap)
	if err != nil {
		t.Fatalf("ReadDispatcherState() error = %v", err)
	}
	return state
}

func (e *streamIntegrationEnv) leaseOptions(holder string, wait time.Duration) StreamLeaseOptions {
	return StreamLeaseOptions{
		Holder:       holder,
		Duration:     time.Minute,
		Wait:         wait,
		PollInterval: 5 * time.Millisecond,
	}
}

type streamIntegrationJetStream struct {
	nats.JetStreamContext
}

func (s streamIntegrationJetStream) StreamInfo(name string) (*nats.StreamInfo, error) {
	return s.JetStreamContext.StreamInfo(name)
}

func (s streamIntegrationJetStream) UpdateStream(config *nats.StreamConfig, options ...nats.JSOpt) (*nats.StreamInfo, error) {
	return s.JetStreamContext.UpdateStream(config, options...)
}

type streamIntegrationLeaseCheckingStream struct {
	StreamClient
	t          *testing.T
	leases     typedcoordv1.LeaseInterface
	leaseName  string
	holder     string
	infoHeld   bool
	updateHeld bool
}

func (s *streamIntegrationLeaseCheckingStream) StreamInfo(name string) (*nats.StreamInfo, error) {
	s.checkLease()
	s.infoHeld = true
	return s.StreamClient.StreamInfo(name)
}

func (s *streamIntegrationLeaseCheckingStream) UpdateStream(config *nats.StreamConfig, options ...nats.JSOpt) (*nats.StreamInfo, error) {
	s.checkLease()
	s.updateHeld = true
	return s.StreamClient.UpdateStream(config, options...)
}

func (s *streamIntegrationLeaseCheckingStream) checkLease() {
	s.t.Helper()

	lease, err := s.leases.Get(context.Background(), s.leaseName, metav1.GetOptions{})
	if err != nil {
		s.t.Errorf("get Lease during stream update: %v", err)
		return
	}
	if lease.Spec.HolderIdentity == nil || *lease.Spec.HolderIdentity != s.holder {
		s.t.Errorf("Lease holder during stream update = %v, want %q", lease.Spec.HolderIdentity, s.holder)
	}
}
