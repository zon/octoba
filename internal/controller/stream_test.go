package controller

import (
	"context"
	"errors"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/nats-io/nats.go"
	"github.com/zon/octoba/internal/apply"
	coordv1 "k8s.io/api/coordination/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/client-go/kubernetes/fake"
)

func TestReconcileRegistersWorkflowOutputAndDeadLetterSubjectsUnderLease(t *testing.T) {
	cfg := testConfig()
	store := &memoryStore{}
	status := &memoryStatus{}
	client := fake.NewSimpleClientset()
	leases := client.CoordinationV1().Leases("octoba")
	holder := "controller-test"

	stream := &controllerStream{
		info: &nats.StreamInfo{
			Created: fixedTime("2026-12-02T12:00:00Z"),
			State:   nats.StreamState{LastSeq: 100},
			Config:  nats.StreamConfig{Name: "octoba", Subjects: []string{"orders.old"}},
		},
		checkLease: func() {
			assertControllerLeaseHeld(t, leases, apply.StreamLeaseName("octoba"), holder)
		},
	}

	reconciler := testReconciler(store, testSecrets(cfg), status)
	reconciler.Stream = stream
	reconciler.Leases = leases
	reconciler.LeaseOptions = testLeaseOptions(holder)

	if err := reconciler.Reconcile(context.Background(), cfg); err != nil {
		t.Fatalf("Reconcile() error = %v", err)
	}

	wantSubjects := []string{
		"orders.old",
		"orders.created",
		"orders.done",
		"orders.failed",
		"orders.manual",
	}
	if got := stream.info.Config.Subjects; !reflect.DeepEqual(got, wantSubjects) {
		t.Errorf("stream subjects = %v, want %v", got, wantSubjects)
	}
	if len(stream.updates) != 1 {
		t.Errorf("stream updates = %d, want 1", len(stream.updates))
	}
	assertControllerLeaseReleased(t, leases, apply.StreamLeaseName("octoba"))

	wantRegistered := []string{
		"orders.created",
		"orders.done",
		"orders.failed",
		"orders.manual",
	}
	if !reflect.DeepEqual(status.last.Status.RegisteredSubjects, wantRegistered) {
		t.Errorf("registeredSubjects = %v, want %v", status.last.Status.RegisteredSubjects, wantRegistered)
	}
	if status.last.Status.Epoch != "2026-12-02T12:00:00Z" {
		t.Errorf("epoch = %q, want 2026-12-02T12:00:00Z", status.last.Status.Epoch)
	}
	for _, name := range []string{"orders-created", "orders-manual"} {
		pattern := "orders.created"
		if name == "orders-manual" {
			pattern = "orders.manual"
		}
		if got := status.last.Status.Patterns[name][pattern]; got != 101 {
			t.Errorf("%s activation = %d, want 101", pattern, got)
		}
	}

	if err := reconciler.Reconcile(context.Background(), cfg); err != nil {
		t.Fatalf("second Reconcile() error = %v", err)
	}
	if len(stream.updates) != 1 {
		t.Errorf("stream updates after unchanged reconcile = %d, want 1", len(stream.updates))
	}
	if got := stream.info.Config.Subjects; !reflect.DeepEqual(got, wantSubjects) {
		t.Errorf("stream subjects after unchanged reconcile = %v, want %v", got, wantSubjects)
	}
	if got := status.last.Status.Patterns["orders-created"]["orders.created"]; got != 101 {
		t.Errorf("unchanged activation = %d, want 101", got)
	}
}

func TestReconcileChangedPatternGetsNextSequenceAndSubjectsStay(t *testing.T) {
	cfg := testConfig()
	store := &memoryStore{}
	status := &memoryStatus{}
	client := fake.NewSimpleClientset()
	leases := client.CoordinationV1().Leases("octoba")
	stream := &controllerStream{
		info: &nats.StreamInfo{
			Created: fixedTime("2026-12-02T12:00:00Z"),
			State:   nats.StreamState{LastSeq: 149},
			Config:  nats.StreamConfig{Name: "octoba", Subjects: []string{"orders.created"}},
		},
	}
	cfg.Status.Epoch = "2026-12-02T12:00:00Z"
	cfg.Status.Patterns = map[string]map[string]uint64{
		"orders-created": {"orders.created": 40},
		"orders-manual":  {"orders.manual": 101},
	}
	cfg.Spec.Triggers[0].Subjects = []string{"orders.updated"}

	reconciler := testReconciler(store, testSecrets(cfg), status)
	reconciler.Stream = stream
	reconciler.Leases = leases
	reconciler.LeaseOptions = testLeaseOptions("controller-test")

	if err := reconciler.Reconcile(context.Background(), cfg); err != nil {
		t.Fatalf("Reconcile() error = %v", err)
	}

	patterns := status.last.Status.Patterns["orders-created"]
	if got := patterns["orders.updated"]; got != 150 {
		t.Errorf("changed activation = %d, want 150", got)
	}
	if _, ok := patterns["orders.created"]; ok {
		t.Errorf("old pattern is still active: %v", patterns)
	}
	if got := status.last.Status.Patterns["orders-manual"]["orders.manual"]; got != 101 {
		t.Errorf("unchanged activation = %d, want 101", got)
	}

	wantSubjects := []string{"orders.created", "orders.done", "orders.failed", "orders.manual", "orders.updated"}
	if got := stream.info.Config.Subjects; !reflect.DeepEqual(got, wantSubjects) {
		t.Errorf("stream subjects = %v, want old and new subjects %v", got, wantSubjects)
	}
}

func TestReconcileResetsActivationSequencesWhenStreamEpochChanges(t *testing.T) {
	cfg := testConfig()
	store := &memoryStore{}
	status := &memoryStatus{}
	client := fake.NewSimpleClientset()
	leases := client.CoordinationV1().Leases("octoba")
	stream := &controllerStream{
		info: &nats.StreamInfo{
			Created: fixedTime("2026-12-03T12:00:00Z"),
			State:   nats.StreamState{LastSeq: 0},
			Config:  nats.StreamConfig{Name: "octoba"},
		},
	}
	cfg.Status.Epoch = "2026-12-02T12:00:00Z"
	cfg.Status.Resume = 101
	cfg.Status.Patterns = map[string]map[string]uint64{
		"orders-created": {"orders.created": 40},
		"orders-manual":  {"orders.manual": 101},
	}

	reconciler := testReconciler(store, testSecrets(cfg), status)
	reconciler.Stream = stream
	reconciler.Leases = leases
	reconciler.LeaseOptions = testLeaseOptions("controller-test")

	if err := reconciler.Reconcile(context.Background(), cfg); err != nil {
		t.Fatalf("Reconcile() error = %v", err)
	}

	if status.last.Status.Epoch != "2026-12-03T12:00:00Z" {
		t.Errorf("epoch = %q, want the recreated stream epoch", status.last.Status.Epoch)
	}
	if status.last.Status.Resume != 0 {
		t.Errorf("resume = %d, want 0 after the stream epoch changes", status.last.Status.Resume)
	}
	for name, pattern := range map[string]string{
		"orders-created": "orders.created",
		"orders-manual":  "orders.manual",
	} {
		if got := status.last.Status.Patterns[name][pattern]; got != 1 {
			t.Errorf("%s activation = %d, want 1", pattern, got)
		}
	}
}

func TestReconcileDoesNotModifyStreamWhenRenderOrSizeFails(t *testing.T) {
	tests := []struct {
		name string
		cfg  func() *apply.OctobaConfig
	}{
		{
			name: "invalid TTL",
			cfg: func() *apply.OctobaConfig {
				cfg := testConfig()
				cfg.Spec.Triggers[0].TTL = "not-a-duration"
				return cfg
			},
		},
		{
			name: "oversized resource",
			cfg: func() *apply.OctobaConfig {
				cfg := testConfig()
				cfg.Spec.Triggers[1].Args = []string{strings.Repeat("a", maxResourceBytes)}
				return cfg
			},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			cfg := tt.cfg()
			store := &memoryStore{}
			status := &memoryStatus{}
			client := fake.NewSimpleClientset()
			leases := client.CoordinationV1().Leases("octoba")
			stream := &controllerStream{
				info: &nats.StreamInfo{
					Created: fixedTime("2026-12-02T12:00:00Z"),
					Config:  nats.StreamConfig{Name: "octoba"},
				},
			}

			reconciler := testReconciler(store, testSecrets(cfg), status)
			reconciler.Stream = stream
			reconciler.Leases = leases
			reconciler.LeaseOptions = testLeaseOptions("controller-test")

			if err := reconciler.Reconcile(context.Background(), cfg); err == nil {
				t.Fatal("Reconcile() error = nil, want validation failure")
			}
			if len(stream.updates) != 0 {
				t.Errorf("stream updates = %d, want none", len(stream.updates))
			}
			if got := stream.info.Config.Subjects; len(got) != 0 {
				t.Errorf("stream subjects = %v, want none", got)
			}
			if len(store.creates)+len(store.updates)+len(store.deletes) != 0 {
				t.Errorf("resource operations = %d, want none", len(store.creates)+len(store.updates)+len(store.deletes))
			}
		})
	}
}

func TestReconcileReportsStreamRejectedSubjectBeforeResourceChanges(t *testing.T) {
	cfg := testConfig()
	store := &memoryStore{}
	status := &memoryStatus{}
	client := fake.NewSimpleClientset()
	leases := client.CoordinationV1().Leases("octoba")
	stream := &controllerStream{
		info: &nats.StreamInfo{
			Created: fixedTime("2026-12-02T12:00:00Z"),
			Config:  nats.StreamConfig{Name: "octoba"},
		},
		updateErr: errors.New("subjects overlap with an existing stream: orders.created"),
	}

	reconciler := testReconciler(store, testSecrets(cfg), status)
	reconciler.Stream = stream
	reconciler.Leases = leases
	reconciler.LeaseOptions = testLeaseOptions("controller-test")

	err := reconciler.Reconcile(context.Background(), cfg)
	if err == nil {
		t.Fatal("Reconcile() error = nil, want a rejected subject")
	}
	if !strings.Contains(err.Error(), "orders.created") {
		t.Errorf("error = %q, want the rejected subject", err)
	}
	assertReady(t, status.last, "False", ReasonStreamRejectedSubject)
	if len(store.creates)+len(store.updates)+len(store.deletes) != 0 {
		t.Errorf("resource operations = %d, want none", len(store.creates)+len(store.updates)+len(store.deletes))
	}
	assertControllerLeaseReleased(t, leases, apply.StreamLeaseName("octoba"))
}

func TestConfigStreamSubjects(t *testing.T) {
	cfg := testConfig()
	cfg.Spec.Triggers[0].Subjects = []string{"orders.created", "orders.new"}
	cfg.Spec.Triggers[0].Out = []apply.OctobaOutput{
		{Subject: "orders.done"},
		{Subject: "orders.reviewed"},
	}
	cfg.Spec.Triggers[1].Subjects = []string{"orders.manual", "orders.new"}
	cfg.Spec.Triggers[1].DeadLetter = nil
	cfg.Spec.DeadLetter = nil

	got := ConfigStreamSubjects(cfg)
	want := []string{
		"orders.created",
		"orders.done",
		"orders.failed",
		"orders.manual",
		"orders.new",
		"orders.reviewed",
	}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("ConfigStreamSubjects() = %v, want %v", got, want)
	}
	if subjects := ConfigStreamSubjects(nil); subjects != nil {
		t.Errorf("ConfigStreamSubjects(nil) = %v, want nil", subjects)
	}
}

func TestConfigStreamSubjectsIncludesScheduleOutputsAndDeadLetters(t *testing.T) {
	cfg := testConfig()
	cfg.Spec.Triggers = nil
	cfg.Spec.Schedule = []apply.OctobaWorkflow{
		{
			Name:       "weekday-report",
			Cron:       "0 9 * * 1-5",
			Command:    []string{"run"},
			Out:        []apply.OctobaOutput{{Subject: "reports.done"}},
			DeadLetter: &apply.OctobaDeadLetter{Subject: "reports.failed", Attempts: 3},
		},
		{
			Name:       "hourly-audit",
			Cron:       "@hourly",
			Command:    []string{"run"},
			Out:        []apply.OctobaOutput{{Subject: "reports.done"}, {Subject: "reports.audit"}},
			DeadLetter: &apply.OctobaDeadLetter{Subject: "reports.failed", Attempts: 1},
		},
	}

	got := ConfigStreamSubjects(cfg)
	want := []string{"reports.audit", "reports.done", "reports.failed"}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("ConfigStreamSubjects() = %v, want %v", got, want)
	}
}

func TestConfigStreamSubjectsIncludesExactWebhookSubjects(t *testing.T) {
	cfg := testConfig()
	cfg.Spec.Triggers = nil
	cfg.Spec.Schedule = nil
	cfg.Spec.Webhooks = []apply.OctobaWebhook{
		{Subject: "github.zon/orders.pr-comment"},
		{Subject: "github.zon/orders.push", Events: []string{"push"}},
		{Subject: "github.zon/orders.pr-comment"},
	}

	got := ConfigStreamSubjects(cfg)
	want := []string{
		"github.zon/orders.pr-comment",
		"github.zon/orders.push",
	}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("ConfigStreamSubjects() = %v, want %v", got, want)
	}
}

func TestReconcileRegistersScheduleSubjectsWithoutTriggerPattern(t *testing.T) {
	cfg := testScheduleConfig("weekday-report", "0 9 * * 1-5")
	cfg.Spec.Schedule[0].Out = []apply.OctobaOutput{{Subject: "reports.done"}}
	cfg.Spec.Schedule[0].DeadLetter = &apply.OctobaDeadLetter{Subject: "reports.failed", Attempts: 3}
	stream := testConsumerStream(100, nil)
	consumers := newFakeConsumerClient()
	name := ConsumerName(cfg)
	consumers.consumers[name] = &nats.ConsumerInfo{Name: name}
	reconciler, _, status := testConsumerReconciler(cfg, stream, consumers)

	if err := reconciler.Reconcile(context.Background(), cfg); err != nil {
		t.Fatalf("Reconcile() error = %v", err)
	}

	wantSubjects := []string{"reports.done", "reports.failed"}
	if got := stream.info.Config.Subjects; !reflect.DeepEqual(got, wantSubjects) {
		t.Errorf("stream subjects = %v, want %v", got, wantSubjects)
	}
	if got := status.last.Status.RegisteredSubjects; !reflect.DeepEqual(got, wantSubjects) {
		t.Errorf("registeredSubjects = %v, want %v", got, wantSubjects)
	}
	if consumers.has(name) {
		t.Errorf("consumer %q still exists, want no consumer for a schedule-only config", name)
	}
	if got := status.last.Status.Consumer; got != "" {
		t.Errorf("status consumer = %q, want none for a schedule-only config", got)
	}
}

func TestReconcileScheduleChangesKeepConsumer(t *testing.T) {
	cfg := testConfig()
	cfg.Spec.Schedule = []apply.OctobaWorkflow{
		{
			Name:       "weekday-report",
			Cron:       "0 9 * * 1-5",
			Command:    []string{"run"},
			Out:        []apply.OctobaOutput{{Subject: "reports.done"}},
			DeadLetter: &apply.OctobaDeadLetter{Subject: "reports.failed", Attempts: 3},
		},
	}
	stream := testConsumerStream(100, []string{"orders.created", "orders.manual"})
	consumers := newFakeConsumerClient()
	reconciler, _, _ := testConsumerReconciler(cfg, stream, consumers)
	ctx := context.Background()

	if err := reconciler.Reconcile(ctx, cfg); err != nil {
		t.Fatalf("Reconcile() error = %v", err)
	}
	name := ConsumerName(cfg)
	adds := consumers.count("add " + name)
	deletes := consumers.count("delete " + name)
	if adds != 1 {
		t.Fatalf("adds = %d, want the consumer created once", adds)
	}

	assertKept := func(step string) {
		t.Helper()
		if err := reconciler.Reconcile(ctx, cfg); err != nil {
			t.Fatalf("%s: Reconcile() error = %v", step, err)
		}
		if got := consumers.count("add " + name); got != adds {
			t.Errorf("%s: adds = %d, want %d", step, got, adds)
		}
		if got := consumers.count("delete " + name); got != deletes {
			t.Errorf("%s: deletes = %d, want %d", step, got, deletes)
		}
	}

	cfg.Spec.Schedule = append(cfg.Spec.Schedule, apply.OctobaWorkflow{
		Name:       "hourly-audit",
		Cron:       "@hourly",
		Command:    []string{"run"},
		Out:        []apply.OctobaOutput{{Subject: "reports.audit"}},
		DeadLetter: &apply.OctobaDeadLetter{Subject: "reports.failed", Attempts: 3},
	})
	assertKept("added schedule")

	cfg.Spec.Schedule[0].Cron = "0 10 * * 1-5"
	cfg.Spec.Schedule[0].Out = []apply.OctobaOutput{{Subject: "reports.reviewed"}}
	cfg.Spec.Schedule[0].DeadLetter = &apply.OctobaDeadLetter{Subject: "reports.dead", Attempts: 2}
	assertKept("changed schedule")

	cfg.Spec.Schedule = cfg.Spec.Schedule[:1]
	assertKept("removed schedule")

	cfg.Spec.Schedule = nil
	assertKept("removed last schedule")
}

type controllerStream struct {
	info       *nats.StreamInfo
	updateErr  error
	updates    []nats.StreamConfig
	checkLease func()
}

func (s *controllerStream) StreamInfo(string) (*nats.StreamInfo, error) {
	s.check()
	info := *s.info
	info.Config.Subjects = append([]string(nil), s.info.Config.Subjects...)
	return &info, nil
}

func (s *controllerStream) UpdateStream(config *nats.StreamConfig, _ ...nats.JSOpt) (*nats.StreamInfo, error) {
	s.check()
	if s.updateErr != nil {
		return nil, s.updateErr
	}
	s.info.Config = *config
	s.info.Config.Subjects = append([]string(nil), config.Subjects...)
	s.updates = append(s.updates, *config)
	info := *s.info
	return &info, nil
}

func (s *controllerStream) check() {
	if s.checkLease != nil {
		s.checkLease()
	}
}

func testLeaseOptions(holder string) apply.StreamLeaseOptions {
	return apply.StreamLeaseOptions{
		Holder:       holder,
		Duration:     time.Minute,
		Wait:         time.Second,
		PollInterval: time.Millisecond,
	}
}

func assertControllerLeaseHeld(
	t *testing.T,
	leases interface {
		Get(context.Context, string, metav1.GetOptions) (*coordv1.Lease, error)
	},
	name string,
	holder string,
) {
	t.Helper()

	lease, err := leases.Get(context.Background(), name, metav1.GetOptions{})
	if err != nil {
		t.Errorf("get stream lease during update: %v", err)
		return
	}
	if lease.Spec.HolderIdentity == nil || *lease.Spec.HolderIdentity != holder {
		t.Errorf("stream lease holder = %v, want %q", lease.Spec.HolderIdentity, holder)
	}
}

func assertControllerLeaseReleased(
	t *testing.T,
	leases interface {
		Get(context.Context, string, metav1.GetOptions) (*coordv1.Lease, error)
	},
	name string,
) {
	t.Helper()

	_, err := leases.Get(context.Background(), name, metav1.GetOptions{})
	if err == nil {
		t.Errorf("stream lease %q still exists after reconcile", name)
	}
}

func fixedTime(value string) time.Time {
	parsed, err := time.Parse(time.RFC3339, value)
	if err != nil {
		panic(err)
	}
	return parsed
}
