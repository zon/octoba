package apply

import (
	"context"
	"errors"
	"reflect"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/nats-io/nats.go"
	"github.com/zon/octoba/internal/config"
	coordv1 "k8s.io/api/coordination/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/client-go/kubernetes/fake"
	typedcoordv1 "k8s.io/client-go/kubernetes/typed/coordination/v1"
	k8stesting "k8s.io/client-go/testing"
)

func TestStreamSubjects(t *testing.T) {
	set := &config.Set{Configs: []*config.Config{
		{
			Triggers: map[string]*config.Workflow{
				"orders.created": {
					Subjects:   []string{"orders.created", "orders.new"},
					Out:        []config.Output{{Subject: "orders.reviewed"}, {Subject: "orders.shipped"}},
					DeadLetter: &config.DeadLetter{Subject: "orders.failed"},
				},
				"orders.updated": {
					Subjects: []string{"orders.updated", "orders.new"},
					Out:      []config.Output{{Subject: "orders.reviewed"}},
				},
			},
		},
		{
			Triggers: map[string]*config.Workflow{
				"billing.created": {
					Subjects:   []string{"billing.created"},
					DeadLetter: &config.DeadLetter{Subject: "orders.failed"},
				},
			},
		},
	}}

	got := StreamSubjects(set)
	want := []string{
		"billing.created",
		"orders.created",
		"orders.failed",
		"orders.new",
		"orders.reviewed",
		"orders.shipped",
		"orders.updated",
	}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("StreamSubjects() = %v, want %v", got, want)
	}
}

func TestStreamSubjectsWithoutConfigs(t *testing.T) {
	if got := StreamSubjects(nil); got != nil {
		t.Errorf("StreamSubjects(nil) = %v, want nil", got)
	}
	if got := StreamSubjects(&config.Set{}); len(got) != 0 {
		t.Errorf("StreamSubjects(empty) = %v, want empty", got)
	}
}

func TestStreamLeaseName(t *testing.T) {
	first := StreamLeaseName("orders")
	second := StreamLeaseName("billing")

	if !strings.HasPrefix(first, StreamLeasePrefix) {
		t.Errorf("StreamLeaseName() = %q, want prefix %q", first, StreamLeasePrefix)
	}
	if first != StreamLeaseName("orders") {
		t.Errorf("StreamLeaseName() is not deterministic: %q", first)
	}
	if first == second {
		t.Errorf("two streams produced the same Lease name %q", first)
	}
}

func TestStreamLeaseOptionsDefaultHolderIsUnique(t *testing.T) {
	first := (StreamLeaseOptions{}).withDefaults()
	second := (StreamLeaseOptions{}).withDefaults()

	if first.Holder == "" {
		t.Fatal("default holder is empty")
	}
	if first.Holder == "octoba" {
		t.Errorf("default holder = %q, want a unique identity", first.Holder)
	}
	if first.Holder == second.Holder {
		t.Errorf("two default holders are both %q, want unique identities", first.Holder)
	}
}

func TestStreamLeaseAvailableRequiresExpiryForSameHolder(t *testing.T) {
	holder := "apply-test"
	seconds := int32(1)
	now := time.Now()
	renewed := metav1.NewMicroTime(now)
	lease := &coordv1.Lease{
		Spec: coordv1.LeaseSpec{
			HolderIdentity:       &holder,
			LeaseDurationSeconds: &seconds,
			RenewTime:            &renewed,
		},
	}

	if streamLeaseAvailable(lease, holder, now) {
		t.Error("streamLeaseAvailable() = true for an unexpired Lease held by the same holder, want false")
	}
	if !streamLeaseAvailable(lease, holder, now.Add(2*time.Second)) {
		t.Error("streamLeaseAvailable() = false for an expired Lease held by the same holder, want true")
	}
}

func TestAcquireStreamLeaseRenewsExpiredLeaseWithSameHolder(t *testing.T) {
	namespace := "octoba"
	leaseName := StreamLeaseName("orders")
	client := fake.NewSimpleClientset()
	leases := client.CoordinationV1().Leases(namespace)
	holder := "apply-test"
	seconds := int32(1)
	expired := metav1.NewMicroTime(time.Now().Add(-time.Minute))
	transitions := int32(2)
	_, err := leases.Create(context.Background(), &coordv1.Lease{
		ObjectMeta: metav1.ObjectMeta{Name: leaseName, Namespace: namespace},
		Spec: coordv1.LeaseSpec{
			HolderIdentity:       &holder,
			LeaseDurationSeconds: &seconds,
			AcquireTime:          &expired,
			RenewTime:            &expired,
			LeaseTransitions:     &transitions,
		},
	}, metav1.CreateOptions{})
	if err != nil {
		t.Fatalf("create expired Lease: %v", err)
	}

	lease, err := AcquireStreamLease(
		context.Background(),
		leases,
		namespace,
		leaseName,
		StreamLeaseOptions{Holder: holder, Duration: time.Minute, Wait: time.Second, PollInterval: time.Millisecond},
	)
	if err != nil {
		t.Fatalf("AcquireStreamLease() error = %v", err)
	}
	if lease.Spec.LeaseTransitions == nil || *lease.Spec.LeaseTransitions != 3 {
		t.Errorf("lease transitions = %v, want 3", lease.Spec.LeaseTransitions)
	}
	if lease.Spec.AcquireTime == nil || !lease.Spec.AcquireTime.Time.After(expired.Time) {
		t.Errorf("lease acquire time = %v, want after %v", lease.Spec.AcquireTime, expired)
	}
}

func TestReleaseStreamLeaseDeletesWithUIDPrecondition(t *testing.T) {
	namespace := "octoba"
	leaseName := StreamLeaseName("orders")
	client := fake.NewSimpleClientset()
	leases := client.CoordinationV1().Leases(namespace)
	holder := "apply-test"
	seconds := int32(60)
	now := metav1.NewMicroTime(time.Now())
	created, err := leases.Create(context.Background(), &coordv1.Lease{
		ObjectMeta: metav1.ObjectMeta{Name: leaseName, Namespace: namespace, UID: "lease-uid"},
		Spec: coordv1.LeaseSpec{
			HolderIdentity:       &holder,
			LeaseDurationSeconds: &seconds,
			AcquireTime:          &now,
			RenewTime:            &now,
		},
	}, metav1.CreateOptions{})
	if err != nil {
		t.Fatalf("create Lease: %v", err)
	}

	if err := ReleaseStreamLease(context.Background(), leases, created); err != nil {
		t.Fatalf("ReleaseStreamLease() error = %v", err)
	}
	assertLeaseReleased(t, leases, leaseName)

	var deleteAction k8stesting.DeleteAction
	for _, action := range client.Actions() {
		if action.GetVerb() == "delete" {
			deleteAction, _ = action.(k8stesting.DeleteAction)
		}
	}
	if deleteAction == nil {
		t.Fatal("ReleaseStreamLease() did not delete the Lease")
	}
	preconditions := deleteAction.GetDeleteOptions().Preconditions
	if preconditions == nil || preconditions.UID == nil || *preconditions.UID != created.UID {
		t.Errorf("delete preconditions = %v, want UID %q", preconditions, created.UID)
	}
}

func TestReleaseStreamLeaseRejectsRecreatedLease(t *testing.T) {
	namespace := "octoba"
	leaseName := StreamLeaseName("orders")
	client := fake.NewSimpleClientset()
	leases := client.CoordinationV1().Leases(namespace)
	holder := "apply-test"
	seconds := int32(60)
	now := metav1.NewMicroTime(time.Now())
	_, err := leases.Create(context.Background(), &coordv1.Lease{
		ObjectMeta: metav1.ObjectMeta{Name: leaseName, Namespace: namespace, UID: "old-uid"},
		Spec: coordv1.LeaseSpec{
			HolderIdentity:       &holder,
			LeaseDurationSeconds: &seconds,
			AcquireTime:          &now,
			RenewTime:            &now,
		},
	}, metav1.CreateOptions{})
	if err != nil {
		t.Fatalf("create Lease: %v", err)
	}
	oldLease, err := leases.Get(context.Background(), leaseName, metav1.GetOptions{})
	if err != nil {
		t.Fatalf("get Lease: %v", err)
	}
	if err := leases.Delete(context.Background(), leaseName, metav1.DeleteOptions{}); err != nil {
		t.Fatalf("delete old Lease: %v", err)
	}
	_, err = leases.Create(context.Background(), &coordv1.Lease{
		ObjectMeta: metav1.ObjectMeta{Name: leaseName, Namespace: namespace, UID: "new-uid"},
		Spec: coordv1.LeaseSpec{
			HolderIdentity:       &holder,
			LeaseDurationSeconds: &seconds,
			AcquireTime:          &now,
			RenewTime:            &now,
		},
	}, metav1.CreateOptions{})
	if err != nil {
		t.Fatalf("create replacement Lease: %v", err)
	}

	if err := ReleaseStreamLease(context.Background(), leases, oldLease); err == nil {
		t.Fatal("ReleaseStreamLease() error = nil, want a recreated Lease error")
	}
	assertLeaseHeld(t, leases, leaseName, holder)
}

func TestAddStreamSubjects(t *testing.T) {
	namespace := "octoba"
	stream := "orders"
	client := fake.NewSimpleClientset()
	leases := client.CoordinationV1().Leases(namespace)
	leaseName := StreamLeaseName(stream)
	holder := "apply-test"

	streamClient := &fakeStreamClient{
		config: nats.StreamConfig{
			Name:     stream,
			Subjects: []string{"orders.existing", "orders.created"},
		},
		checkLease: func() {
			assertLeaseHeld(t, leases, leaseName, holder)
		},
	}

	info, err := AddStreamSubjects(
		context.Background(),
		streamClient,
		leases,
		namespace,
		stream,
		[]string{"orders.created", "orders.failed", "orders.reviewed"},
		StreamLeaseOptions{Holder: holder, Duration: time.Minute, Wait: time.Second, PollInterval: time.Millisecond},
	)
	if err != nil {
		t.Fatalf("AddStreamSubjects() error = %v", err)
	}

	want := []string{"orders.existing", "orders.created", "orders.failed", "orders.reviewed"}
	if !reflect.DeepEqual(info.Config.Subjects, want) {
		t.Errorf("subjects = %v, want %v", info.Config.Subjects, want)
	}
	if len(streamClient.updates) != 1 {
		t.Errorf("UpdateStream calls = %d, want 1", len(streamClient.updates))
	}
	if !reflect.DeepEqual(streamClient.updates[0].Subjects, want) {
		t.Errorf("updated subjects = %v, want %v", streamClient.updates[0].Subjects, want)
	}
	assertLeaseReleased(t, leases, leaseName)
}

func TestAddStreamSubjectsMergesConcurrentChange(t *testing.T) {
	namespace := "octoba"
	stream := "orders"
	client := fake.NewSimpleClientset()
	leases := client.CoordinationV1().Leases(namespace)

	infoCalls := 0
	streamClient := &fakeStreamClient{
		config: nats.StreamConfig{
			Name:     stream,
			Subjects: []string{"orders.existing"},
		},
	}
	streamClient.onStreamInfo = func() {
		infoCalls++
		if infoCalls == 1 {
			streamClient.config.Subjects = append(streamClient.config.Subjects, "orders.concurrent")
		}
	}

	info, err := AddStreamSubjects(
		context.Background(),
		streamClient,
		leases,
		namespace,
		stream,
		[]string{"orders.created"},
		StreamLeaseOptions{Holder: "apply-test", Duration: time.Minute, Wait: time.Second, PollInterval: time.Millisecond},
	)
	if err != nil {
		t.Fatalf("AddStreamSubjects() error = %v", err)
	}

	want := []string{"orders.existing", "orders.concurrent", "orders.created"}
	if !reflect.DeepEqual(info.Config.Subjects, want) {
		t.Errorf("subjects = %v, want %v", info.Config.Subjects, want)
	}
	if len(streamClient.updates) != 1 {
		t.Fatalf("UpdateStream calls = %d, want 1", len(streamClient.updates))
	}
	if !reflect.DeepEqual(streamClient.updates[0].Subjects, want) {
		t.Errorf("updated subjects = %v, want %v", streamClient.updates[0].Subjects, want)
	}
	assertLeaseReleased(t, leases, StreamLeaseName(stream))
}

func TestAddStreamSubjectsDoesNotMutateStreamInfo(t *testing.T) {
	namespace := "octoba"
	stream := "orders"
	client := fake.NewSimpleClientset()
	leases := client.CoordinationV1().Leases(namespace)

	subjects := make([]string, 1, 4)
	subjects[0] = "orders.existing"
	streamClient := &fakeStreamClient{
		config: nats.StreamConfig{Name: stream, Subjects: subjects},
	}

	_, err := AddStreamSubjects(
		context.Background(),
		streamClient,
		leases,
		namespace,
		stream,
		[]string{"orders.created"},
		StreamLeaseOptions{Holder: "apply-test", Duration: time.Minute, Wait: time.Second, PollInterval: time.Millisecond},
	)
	if err != nil {
		t.Fatalf("AddStreamSubjects() error = %v", err)
	}

	if subjects[:cap(subjects)][1] != "" {
		t.Errorf("stream info subjects backing array changed: %v", subjects[:cap(subjects)])
	}
	assertLeaseReleased(t, leases, StreamLeaseName(stream))
}

func TestAddStreamSubjectsKeepsExistingSubjects(t *testing.T) {
	namespace := "octoba"
	stream := "orders"
	client := fake.NewSimpleClientset()
	leases := client.CoordinationV1().Leases(namespace)

	streamClient := &fakeStreamClient{
		config: nats.StreamConfig{
			Name:     stream,
			Subjects: []string{"orders.existing", "orders.created", "orders.created"},
		},
	}

	info, err := AddStreamSubjects(
		context.Background(),
		streamClient,
		leases,
		namespace,
		stream,
		[]string{"orders.created"},
		StreamLeaseOptions{Holder: "apply-test", Duration: time.Minute, Wait: time.Second, PollInterval: time.Millisecond},
	)
	if err != nil {
		t.Fatalf("AddStreamSubjects() error = %v", err)
	}

	want := []string{"orders.existing", "orders.created", "orders.created"}
	if !reflect.DeepEqual(info.Config.Subjects, want) {
		t.Errorf("subjects = %v, want %v", info.Config.Subjects, want)
	}
	if len(streamClient.updates) != 0 {
		t.Errorf("UpdateStream calls = %d, want 0", len(streamClient.updates))
	}
	assertLeaseReleased(t, leases, StreamLeaseName(stream))
}

func TestAddStreamSubjectsRejectsStreamError(t *testing.T) {
	namespace := "octoba"
	stream := "orders"
	client := fake.NewSimpleClientset()
	leases := client.CoordinationV1().Leases(namespace)

	streamClient := &fakeStreamClient{
		config:    nats.StreamConfig{Name: stream, Subjects: []string{"orders.existing"}},
		updateErr: errors.New("subjects overlap with an existing stream: orders.failed"),
	}

	_, err := AddStreamSubjects(
		context.Background(),
		streamClient,
		leases,
		namespace,
		stream,
		[]string{"orders.failed"},
		StreamLeaseOptions{Holder: "apply-test", Duration: time.Minute, Wait: time.Second, PollInterval: time.Millisecond},
	)

	if err == nil {
		t.Fatal("AddStreamSubjects() error = nil, want an error")
	}
	for _, part := range []string{stream, "orders.failed", "existing stream"} {
		if !strings.Contains(err.Error(), part) {
			t.Errorf("error = %q, want it to contain %q", err, part)
		}
	}
	assertLeaseReleased(t, leases, StreamLeaseName(stream))
}

func TestAddStreamSubjectsRejectsStreamLookupError(t *testing.T) {
	namespace := "octoba"
	stream := "orders"
	client := fake.NewSimpleClientset()
	leases := client.CoordinationV1().Leases(namespace)

	streamClient := &fakeStreamClient{streamErr: errors.New("stream not found")}

	_, err := AddStreamSubjects(
		context.Background(),
		streamClient,
		leases,
		namespace,
		stream,
		[]string{"orders.created"},
		StreamLeaseOptions{Holder: "apply-test", Duration: time.Minute, Wait: time.Second, PollInterval: time.Millisecond},
	)

	if err == nil {
		t.Fatal("AddStreamSubjects() error = nil, want an error")
	}
	for _, part := range []string{stream, "stream not found"} {
		if !strings.Contains(err.Error(), part) {
			t.Errorf("error = %q, want it to contain %q", err, part)
		}
	}
	if len(streamClient.updates) != 0 {
		t.Errorf("UpdateStream calls = %d, want 0", len(streamClient.updates))
	}
	assertLeaseReleased(t, leases, StreamLeaseName(stream))
}

func TestAddStreamSubjectsReleasesLeaseWhenContextCanceled(t *testing.T) {
	namespace := "octoba"
	stream := "orders"
	client := fake.NewSimpleClientset()
	leases := contextCheckingLeases{LeaseInterface: client.CoordinationV1().Leases(namespace)}
	leaseName := StreamLeaseName(stream)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	streamClient := &fakeStreamClient{
		config: nats.StreamConfig{Name: stream},
		onInfo: cancel,
	}

	if _, err := AddStreamSubjects(
		ctx,
		streamClient,
		leases,
		namespace,
		stream,
		[]string{"orders.created"},
		StreamLeaseOptions{Holder: "apply-test", Duration: time.Minute, Wait: time.Second, PollInterval: time.Millisecond},
	); err != nil {
		t.Fatalf("AddStreamSubjects() error = %v", err)
	}
	assertLeaseReleased(t, leases, leaseName)
}

func TestAddStreamSubjectsReleasesLeaseOnPanic(t *testing.T) {
	namespace := "octoba"
	stream := "orders"
	client := fake.NewSimpleClientset()
	leases := client.CoordinationV1().Leases(namespace)
	leaseName := StreamLeaseName(stream)
	streamClient := &fakeStreamClient{
		config: nats.StreamConfig{Name: stream},
		onInfo: func() { panic("action panicked") },
	}

	func() {
		defer func() {
			if recovered := recover(); recovered == nil {
				t.Error("AddStreamSubjects() did not panic")
			}
		}()
		_, _ = AddStreamSubjects(
			context.Background(),
			streamClient,
			leases,
			namespace,
			stream,
			[]string{"orders.created"},
			StreamLeaseOptions{Holder: "apply-test", Duration: time.Minute, Wait: time.Second, PollInterval: time.Millisecond},
		)
	}()
	assertLeaseReleased(t, leases, leaseName)
}

func TestAddStreamSubjectsCombinesActionAndReleaseErrors(t *testing.T) {
	namespace := "octoba"
	stream := "orders"
	client := fake.NewSimpleClientset()
	actionErr := errors.New("stream lookup failed")
	releaseErr := errors.New("delete failed")
	leases := failingDeleteLeases{
		LeaseInterface: client.CoordinationV1().Leases(namespace),
		err:            releaseErr,
	}
	streamClient := &fakeStreamClient{streamErr: actionErr}

	_, err := AddStreamSubjects(
		context.Background(),
		streamClient,
		leases,
		namespace,
		stream,
		[]string{"orders.created"},
		StreamLeaseOptions{Holder: "apply-test", Duration: time.Minute, Wait: time.Second, PollInterval: time.Millisecond},
	)
	if !errors.Is(err, actionErr) {
		t.Errorf("error = %v, want it to wrap action error %v", err, actionErr)
	}
	if !errors.Is(err, releaseErr) {
		t.Errorf("error = %v, want it to wrap release error %v", err, releaseErr)
	}
}

func TestAddStreamSubjectsRenewsLeaseDuringAction(t *testing.T) {
	namespace := "octoba"
	stream := "orders"
	client := fake.NewSimpleClientset()
	leases := client.CoordinationV1().Leases(namespace)
	leaseName := StreamLeaseName(stream)
	holder := "apply-test"
	entered := make(chan struct{})
	release := make(chan struct{})

	var once sync.Once
	streamClient := &fakeStreamClient{
		config: nats.StreamConfig{Name: stream},
		onInfo: func() {
			once.Do(func() {
				close(entered)
				<-release
			})
		},
	}

	done := make(chan error, 1)
	go func() {
		_, err := AddStreamSubjects(
			context.Background(),
			streamClient,
			leases,
			namespace,
			stream,
			[]string{"orders.created"},
			StreamLeaseOptions{Holder: holder, Duration: time.Second, Wait: time.Second, PollInterval: 5 * time.Millisecond},
		)
		done <- err
	}()

	<-entered
	time.Sleep(1200 * time.Millisecond)
	assertLeaseHeld(t, leases, leaseName, holder)
	if lease, err := AcquireStreamLease(
		context.Background(),
		leases,
		namespace,
		leaseName,
		StreamLeaseOptions{Holder: "other", Wait: 100 * time.Millisecond, PollInterval: 5 * time.Millisecond},
	); err == nil {
		t.Fatalf("AcquireStreamLease() during action acquired Lease held by %q", *lease.Spec.HolderIdentity)
	}

	close(release)
	if err := <-done; err != nil {
		t.Fatalf("AddStreamSubjects() error = %v", err)
	}
	assertLeaseReleased(t, leases, leaseName)
}

func TestAddStreamSubjectsRejectsLostLease(t *testing.T) {
	namespace := "octoba"
	stream := "orders"
	client := fake.NewSimpleClientset()
	leases := client.CoordinationV1().Leases(namespace)
	leaseName := StreamLeaseName(stream)
	entered := make(chan struct{})
	release := make(chan struct{})

	var once sync.Once
	streamClient := &fakeStreamClient{
		config: nats.StreamConfig{Name: stream},
		onInfo: func() {
			once.Do(func() {
				close(entered)
				<-release
			})
		},
	}

	done := make(chan error, 1)
	go func() {
		_, err := AddStreamSubjects(
			context.Background(),
			streamClient,
			leases,
			namespace,
			stream,
			[]string{"orders.created"},
			StreamLeaseOptions{Holder: "apply-test", Duration: time.Second, Wait: time.Second, PollInterval: 5 * time.Millisecond},
		)
		done <- err
	}()

	<-entered
	lease, err := leases.Get(context.Background(), leaseName, metav1.GetOptions{})
	if err != nil {
		t.Fatalf("get active Lease: %v", err)
	}
	other := "other"
	lease.Spec.HolderIdentity = &other
	if _, err := leases.Update(context.Background(), lease, metav1.UpdateOptions{}); err != nil {
		t.Fatalf("take over Lease: %v", err)
	}
	time.Sleep(500 * time.Millisecond)
	close(release)

	if err := <-done; err == nil {
		t.Fatal("AddStreamSubjects() error = nil, want a lost lease error")
	}
	assertLeaseHeld(t, leases, leaseName, "other")
}

func TestAddStreamSubjectsWaitsForLease(t *testing.T) {
	namespace := "octoba"
	stream := "orders"
	client := fake.NewSimpleClientset()
	leases := client.CoordinationV1().Leases(namespace)
	leaseName := StreamLeaseName(stream)
	createHeldLease(t, leases, namespace, leaseName, "other", time.Minute)

	streamClient := &fakeStreamClient{config: nats.StreamConfig{Name: stream}}
	go func() {
		time.Sleep(20 * time.Millisecond)
		_ = leases.Delete(context.Background(), leaseName, metav1.DeleteOptions{})
	}()

	_, err := AddStreamSubjects(
		context.Background(),
		streamClient,
		leases,
		namespace,
		stream,
		[]string{"orders.created"},
		StreamLeaseOptions{Holder: "apply-test", Duration: time.Minute, Wait: 2 * time.Second, PollInterval: 5 * time.Millisecond},
	)
	if err != nil {
		t.Fatalf("AddStreamSubjects() error = %v", err)
	}
	if len(streamClient.updates) != 1 {
		t.Errorf("UpdateStream calls = %d, want 1", len(streamClient.updates))
	}
	assertLeaseReleased(t, leases, leaseName)
}

func TestAddStreamSubjectsFailsWhenLeaseIsBusy(t *testing.T) {
	namespace := "octoba"
	stream := "orders"
	client := fake.NewSimpleClientset()
	leases := client.CoordinationV1().Leases(namespace)
	leaseName := StreamLeaseName(stream)
	createHeldLease(t, leases, namespace, leaseName, "other", time.Minute)

	streamClient := &fakeStreamClient{config: nats.StreamConfig{Name: stream}}

	_, err := AddStreamSubjects(
		context.Background(),
		streamClient,
		leases,
		namespace,
		stream,
		[]string{"orders.created"},
		StreamLeaseOptions{Holder: "apply-test", Duration: time.Minute, Wait: 20 * time.Millisecond, PollInterval: 5 * time.Millisecond},
	)

	if err == nil {
		t.Fatal("AddStreamSubjects() error = nil, want an error")
	}
	for _, part := range []string{leaseName, namespace, "not acquired"} {
		if !strings.Contains(err.Error(), part) {
			t.Errorf("error = %q, want it to contain %q", err, part)
		}
	}
	if len(streamClient.calls) != 0 {
		t.Errorf("stream calls = %v, want none before the lease is acquired", streamClient.calls)
	}

	lease, err := leases.Get(context.Background(), leaseName, metav1.GetOptions{})
	if err != nil {
		t.Fatalf("get held Lease: %v", err)
	}
	if lease.Spec.HolderIdentity == nil || *lease.Spec.HolderIdentity != "other" {
		t.Errorf("lease holder = %v, want other", lease.Spec.HolderIdentity)
	}
}

func TestAcquireStreamLeaseTakesOverExpiredLease(t *testing.T) {
	namespace := "octoba"
	leaseName := StreamLeaseName("orders")
	client := fake.NewSimpleClientset()
	leases := client.CoordinationV1().Leases(namespace)
	holder := "other"
	seconds := int32(1)
	expired := metav1.NewMicroTime(time.Now().Add(-time.Minute))
	_, err := leases.Create(context.Background(), &coordv1.Lease{
		ObjectMeta: metav1.ObjectMeta{Name: leaseName, Namespace: namespace},
		Spec: coordv1.LeaseSpec{
			HolderIdentity:       &holder,
			LeaseDurationSeconds: &seconds,
			AcquireTime:          &expired,
			RenewTime:            &expired,
		},
	}, metav1.CreateOptions{})
	if err != nil {
		t.Fatalf("create expired Lease: %v", err)
	}

	lease, err := AcquireStreamLease(
		context.Background(),
		leases,
		namespace,
		leaseName,
		StreamLeaseOptions{Holder: "apply-test", Duration: time.Minute, Wait: time.Second, PollInterval: time.Millisecond},
	)
	if err != nil {
		t.Fatalf("AcquireStreamLease() error = %v", err)
	}
	if lease.Spec.HolderIdentity == nil || *lease.Spec.HolderIdentity != "apply-test" {
		t.Errorf("lease holder = %v, want apply-test", lease.Spec.HolderIdentity)
	}
	if lease.Spec.LeaseTransitions == nil || *lease.Spec.LeaseTransitions != 1 {
		t.Errorf("lease transitions = %v, want 1", lease.Spec.LeaseTransitions)
	}
}

type contextCheckingLeases struct {
	typedcoordv1.LeaseInterface
}

func (l contextCheckingLeases) Get(ctx context.Context, name string, opts metav1.GetOptions) (*coordv1.Lease, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	return l.LeaseInterface.Get(ctx, name, opts)
}

func (l contextCheckingLeases) Delete(ctx context.Context, name string, opts metav1.DeleteOptions) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	return l.LeaseInterface.Delete(ctx, name, opts)
}

type failingDeleteLeases struct {
	typedcoordv1.LeaseInterface
	err error
}

func (l failingDeleteLeases) Delete(ctx context.Context, name string, opts metav1.DeleteOptions) error {
	return l.err
}

type fakeStreamClient struct {
	config       nats.StreamConfig
	streamErr    error
	updateErr    error
	updates      []nats.StreamConfig
	calls        []string
	checkLease   func()
	onInfo       func()
	onStreamInfo func()
}

func (f *fakeStreamClient) StreamInfo(name string) (*nats.StreamInfo, error) {
	f.calls = append(f.calls, "StreamInfo")
	if f.checkLease != nil {
		f.checkLease()
	}
	if f.onInfo != nil {
		f.onInfo()
	}
	if f.streamErr != nil {
		return nil, f.streamErr
	}
	config := f.config
	info := &nats.StreamInfo{Config: config}
	if f.onStreamInfo != nil {
		f.onStreamInfo()
	}
	return info, nil
}

func (f *fakeStreamClient) UpdateStream(config *nats.StreamConfig, options ...nats.JSOpt) (*nats.StreamInfo, error) {
	f.calls = append(f.calls, "UpdateStream")
	if f.checkLease != nil {
		f.checkLease()
	}
	if f.updateErr != nil {
		return nil, f.updateErr
	}
	f.config = *config
	f.updates = append(f.updates, *config)
	return &nats.StreamInfo{Config: *config}, nil
}

func createHeldLease(t *testing.T, leases interface {
	Create(context.Context, *coordv1.Lease, metav1.CreateOptions) (*coordv1.Lease, error)
}, namespace, name, holder string, duration time.Duration) {
	t.Helper()

	now := metav1.NewMicroTime(time.Now())
	seconds := int32(duration / time.Second)
	if seconds < 1 {
		seconds = 1
	}
	_, err := leases.Create(context.Background(), &coordv1.Lease{
		ObjectMeta: metav1.ObjectMeta{Name: name, Namespace: namespace},
		Spec: coordv1.LeaseSpec{
			HolderIdentity:       &holder,
			LeaseDurationSeconds: &seconds,
			AcquireTime:          &now,
			RenewTime:            &now,
		},
	}, metav1.CreateOptions{})
	if err != nil {
		t.Fatalf("create held Lease: %v", err)
	}
}

func assertLeaseHeld(t *testing.T, leases interface {
	Get(context.Context, string, metav1.GetOptions) (*coordv1.Lease, error)
}, name, holder string) {
	t.Helper()

	lease, err := leases.Get(context.Background(), name, metav1.GetOptions{})
	if err != nil {
		t.Errorf("get stream update Lease: %v", err)
		return
	}
	if lease.Spec.HolderIdentity == nil || *lease.Spec.HolderIdentity != holder {
		t.Errorf("lease holder = %v, want %q", lease.Spec.HolderIdentity, holder)
	}
}

func assertLeaseReleased(t *testing.T, leases interface {
	Get(context.Context, string, metav1.GetOptions) (*coordv1.Lease, error)
}, name string) {
	t.Helper()

	_, err := leases.Get(context.Background(), name, metav1.GetOptions{})
	if !apierrors.IsNotFound(err) {
		t.Errorf("stream update Lease still exists: err = %v", err)
	}
}
