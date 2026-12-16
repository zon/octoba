package apply

import (
	"context"
	"crypto/rand"
	"errors"
	"fmt"
	"os"
	"sort"
	"strings"
	"time"

	"github.com/nats-io/nats.go"
	"github.com/zon/octoba/internal/config"
	coordv1 "k8s.io/api/coordination/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	typedcoordv1 "k8s.io/client-go/kubernetes/typed/coordination/v1"
)

const (
	// StreamLeasePrefix starts the name of every stream update Lease.
	StreamLeasePrefix = "octoba-stream-"

	defaultStreamLeaseDuration = 15 * time.Second
	defaultStreamLeaseWait     = 30 * time.Second
	defaultStreamLeasePoll     = 100 * time.Millisecond
	streamLeaseReleaseTimeout  = 5 * time.Second
)

// StreamClient is the subset of a NATS connection that stream updates need.
type StreamClient interface {
	StreamInfo(name string) (*nats.StreamInfo, error)
	UpdateStream(config *nats.StreamConfig, options ...nats.JSOpt) (*nats.StreamInfo, error)
}

// StreamLeaseOptions controls how apply acquires the stream update Lease.
type StreamLeaseOptions struct {
	Holder       string
	Duration     time.Duration
	Wait         time.Duration
	PollInterval time.Duration
}

// StreamSubjects returns every subject the config set needs on the stream:
// workflow patterns, output subjects, and dead-letter subjects. It returns them
// once each in sorted order.
func StreamSubjects(set *config.Set) []string {
	if set == nil {
		return nil
	}

	seen := make(map[string]struct{})
	for _, cfg := range set.Configs {
		if cfg == nil {
			continue
		}
		for _, pattern := range sortedPatterns(cfg) {
			seen[pattern] = struct{}{}
			workflow := cfg.Triggers[pattern]
			if workflow == nil {
				continue
			}
			for _, subject := range workflow.Subjects {
				addSubject(seen, subject)
			}
			for _, output := range workflow.Out {
				addSubject(seen, output.Subject)
			}
			if workflow.DeadLetter != nil {
				addSubject(seen, workflow.DeadLetter.Subject)
			}
		}
	}

	subjects := make([]string, 0, len(seen))
	for subject := range seen {
		subjects = append(subjects, subject)
	}
	sort.Strings(subjects)
	return subjects
}

// StreamLeaseName is the deterministic Lease name for a stream.
func StreamLeaseName(stream string) string {
	return StreamLeasePrefix + shortNameHash(stream)
}

// AddStreamSubjects adds every missing subject to the stream while holding the
// stream update Lease. It never removes a subject.
func AddStreamSubjects(
	ctx context.Context,
	client StreamClient,
	leases typedcoordv1.LeaseInterface,
	namespace string,
	stream string,
	required []string,
	options StreamLeaseOptions,
) (*nats.StreamInfo, error) {
	if client == nil {
		return nil, fmt.Errorf("stream %q: NATS client is nil", stream)
	}
	if leases == nil {
		return nil, fmt.Errorf("stream %q: Lease client is nil", stream)
	}

	return withStreamLease(ctx, leases, namespace, stream, options, func() (*nats.StreamInfo, error) {
		return updateStreamSubjects(client, stream, required)
	})
}

// ReadStream returns the stream info while holding the stream update Lease.
func ReadStream(
	ctx context.Context,
	client StreamClient,
	leases typedcoordv1.LeaseInterface,
	namespace string,
	stream string,
	options StreamLeaseOptions,
) (*nats.StreamInfo, error) {
	if client == nil {
		return nil, fmt.Errorf("stream %q: NATS client is nil", stream)
	}
	if leases == nil {
		return nil, fmt.Errorf("stream %q: Lease client is nil", stream)
	}

	return withStreamLease(ctx, leases, namespace, stream, options, func() (*nats.StreamInfo, error) {
		return readStreamInfo(client, stream)
	})
}

func withStreamLease(
	ctx context.Context,
	leases typedcoordv1.LeaseInterface,
	namespace string,
	stream string,
	options StreamLeaseOptions,
	action func() (*nats.StreamInfo, error),
) (info *nats.StreamInfo, err error) {
	options = options.withDefaults()
	lease, err := AcquireStreamLease(ctx, leases, namespace, StreamLeaseName(stream), options)
	if err != nil {
		return nil, err
	}
	defer func() {
		releaseCtx, cancelRelease := context.WithTimeout(context.WithoutCancel(ctx), streamLeaseReleaseTimeout)
		defer cancelRelease()
		if releaseErr := ReleaseStreamLease(releaseCtx, leases, lease); releaseErr != nil {
			err = errors.Join(err, releaseErr)
		}
	}()

	renewCtx, cancelRenew := context.WithCancel(context.WithoutCancel(ctx))
	renewDone := make(chan struct{})
	var renewErr error
	go func() {
		defer close(renewDone)
		renewErr = renewStreamLease(renewCtx, leases, lease, options)
	}()
	defer func() {
		cancelRenew()
		<-renewDone
	}()

	info, actionErr := action()
	cancelRenew()
	<-renewDone
	if actionErr != nil {
		return nil, actionErr
	}
	if renewErr != nil {
		return nil, renewErr
	}
	return info, nil
}

func renewStreamLease(
	ctx context.Context,
	leases typedcoordv1.LeaseInterface,
	lease *coordv1.Lease,
	options StreamLeaseOptions,
) error {
	duration := time.Duration(*durationSeconds(options.Duration)) * time.Second
	ticker := time.NewTicker(duration / 3)
	defer ticker.Stop()

	lastRenewed := time.Now()
	if lease.Spec.RenewTime != nil {
		lastRenewed = lease.Spec.RenewTime.Time
	}
	for {
		select {
		case <-ctx.Done():
			return nil
		case <-ticker.C:
			renewed, err := tryRenewStreamLease(ctx, leases, lease.Name, options.Holder, options.Duration)
			if err != nil {
				if time.Since(lastRenewed) < duration {
					continue
				}
				return fmt.Errorf("renew stream update lease %q: %w", lease.Name, err)
			}
			if !renewed {
				return fmt.Errorf("stream update lease %q: lost holder %q", lease.Name, options.Holder)
			}
			lastRenewed = time.Now()
		}
	}
}

func tryRenewStreamLease(
	ctx context.Context,
	leases typedcoordv1.LeaseInterface,
	name string,
	holder string,
	duration time.Duration,
) (bool, error) {
	current, err := leases.Get(ctx, name, metav1.GetOptions{})
	if apierrors.IsNotFound(err) {
		return false, nil
	}
	if err != nil {
		return false, fmt.Errorf("get stream update lease %q: %w", name, err)
	}
	if current.Spec.HolderIdentity == nil || *current.Spec.HolderIdentity != holder {
		return false, nil
	}

	now := metav1.NewMicroTime(time.Now())
	current.Spec.LeaseDurationSeconds = durationSeconds(duration)
	current.Spec.RenewTime = &now
	_, err = leases.Update(ctx, current, metav1.UpdateOptions{})
	if apierrors.IsNotFound(err) || apierrors.IsConflict(err) {
		return false, nil
	}
	if err != nil {
		return false, fmt.Errorf("update stream update lease %q: %w", name, err)
	}
	return true, nil
}

// AcquireStreamLease creates or takes over a Lease, waiting until it is free.
func AcquireStreamLease(
	ctx context.Context,
	leases typedcoordv1.LeaseInterface,
	namespace string,
	name string,
	options StreamLeaseOptions,
) (*coordv1.Lease, error) {
	options = options.withDefaults()

	deadline := time.Now().Add(options.Wait)
	for {
		lease, err := tryAcquireStreamLease(ctx, leases, namespace, name, options)
		if err != nil {
			return nil, err
		}
		if lease != nil {
			return lease, nil
		}
		if !time.Now().Before(deadline) {
			return nil, fmt.Errorf(
				"stream update lease %q in namespace %q: not acquired within %s",
				name,
				namespace,
				options.Wait,
			)
		}

		wait := options.PollInterval
		if remaining := time.Until(deadline); remaining < wait {
			wait = remaining
		}
		select {
		case <-ctx.Done():
			return nil, fmt.Errorf("stream update lease %q in namespace %q: %w", name, namespace, ctx.Err())
		case <-time.After(wait):
		}
	}
}

// ReleaseStreamLease deletes a Lease this process holds.
func ReleaseStreamLease(ctx context.Context, leases typedcoordv1.LeaseInterface, lease *coordv1.Lease) error {
	if lease == nil {
		return nil
	}

	current, err := leases.Get(ctx, lease.Name, metav1.GetOptions{})
	if apierrors.IsNotFound(err) {
		return nil
	}
	if err != nil {
		return fmt.Errorf("get stream update lease %q: %w", lease.Name, err)
	}
	if lease.Spec.HolderIdentity == nil ||
		current.Spec.HolderIdentity == nil ||
		*current.Spec.HolderIdentity != *lease.Spec.HolderIdentity ||
		(lease.UID != "" && current.UID != lease.UID) {
		return fmt.Errorf("stream update lease %q: not held by this process", lease.Name)
	}
	deleteOptions := metav1.DeleteOptions{
		Preconditions: &metav1.Preconditions{UID: &current.UID},
	}
	if err := leases.Delete(ctx, lease.Name, deleteOptions); err != nil && !apierrors.IsNotFound(err) {
		return fmt.Errorf("release stream update lease %q: %w", lease.Name, err)
	}
	return nil
}

func newStreamLeaseHolder() string {
	host, err := os.Hostname()
	if err != nil {
		host = "unknown"
	}
	return fmt.Sprintf("%s-%d-%s", host, os.Getpid(), rand.Text())
}

func (o StreamLeaseOptions) withDefaults() StreamLeaseOptions {
	if o.Holder == "" {
		o.Holder = newStreamLeaseHolder()
	}
	if o.Duration <= 0 {
		o.Duration = defaultStreamLeaseDuration
	}
	if o.Wait <= 0 {
		o.Wait = defaultStreamLeaseWait
	}
	if o.PollInterval <= 0 {
		o.PollInterval = defaultStreamLeasePoll
	}
	return o
}

func tryAcquireStreamLease(
	ctx context.Context,
	leases typedcoordv1.LeaseInterface,
	namespace string,
	name string,
	options StreamLeaseOptions,
) (*coordv1.Lease, error) {
	now := metav1.NewMicroTime(time.Now())
	lease, err := leases.Get(ctx, name, metav1.GetOptions{})
	if apierrors.IsNotFound(err) {
		return createStreamLease(ctx, leases, namespace, name, options, now)
	}
	if err != nil {
		return nil, fmt.Errorf("get stream update lease %q: %w", name, err)
	}

	if !streamLeaseAvailable(lease, options.Holder, time.Now()) {
		return nil, nil
	}

	lease.Spec.HolderIdentity = &options.Holder
	lease.Spec.LeaseDurationSeconds = durationSeconds(options.Duration)
	lease.Spec.RenewTime = &now
	lease.Spec.AcquireTime = &now
	transitions := int32(0)
	if lease.Spec.LeaseTransitions != nil {
		transitions = *lease.Spec.LeaseTransitions
	}
	transitions++
	lease.Spec.LeaseTransitions = &transitions
	updated, err := leases.Update(ctx, lease, metav1.UpdateOptions{})
	if apierrors.IsConflict(err) || apierrors.IsNotFound(err) {
		return nil, nil
	}
	if err != nil {
		return nil, fmt.Errorf("update stream update lease %q: %w", name, err)
	}
	return updated, nil
}

func createStreamLease(
	ctx context.Context,
	leases typedcoordv1.LeaseInterface,
	namespace string,
	name string,
	options StreamLeaseOptions,
	now metav1.MicroTime,
) (*coordv1.Lease, error) {
	lease := &coordv1.Lease{
		ObjectMeta: metav1.ObjectMeta{Name: name, Namespace: namespace},
		Spec: coordv1.LeaseSpec{
			HolderIdentity:       &options.Holder,
			LeaseDurationSeconds: durationSeconds(options.Duration),
			AcquireTime:          &now,
			RenewTime:            &now,
		},
	}
	created, err := leases.Create(ctx, lease, metav1.CreateOptions{})
	if apierrors.IsAlreadyExists(err) {
		return nil, nil
	}
	if err != nil {
		return nil, fmt.Errorf("create stream update lease %q: %w", name, err)
	}
	return created, nil
}

func streamLeaseAvailable(lease *coordv1.Lease, _ string, now time.Time) bool {
	if lease.Spec.HolderIdentity == nil || *lease.Spec.HolderIdentity == "" {
		return true
	}
	if lease.Spec.RenewTime == nil {
		return true
	}

	duration := defaultStreamLeaseDuration
	if lease.Spec.LeaseDurationSeconds != nil && *lease.Spec.LeaseDurationSeconds > 0 {
		duration = time.Duration(*lease.Spec.LeaseDurationSeconds) * time.Second
	}
	return !now.Before(lease.Spec.RenewTime.Add(duration))
}

func durationSeconds(duration time.Duration) *int32 {
	seconds := int32((duration + time.Second - 1) / time.Second)
	return &seconds
}

func readStreamInfo(client StreamClient, stream string) (*nats.StreamInfo, error) {
	info, err := client.StreamInfo(stream)
	if err != nil {
		return nil, fmt.Errorf("stream %q: %w", stream, err)
	}
	if info == nil {
		return nil, fmt.Errorf("stream %q: not found", stream)
	}
	return info, nil
}

func updateStreamSubjects(client StreamClient, stream string, required []string) (*nats.StreamInfo, error) {
	info, err := readStreamInfo(client, stream)
	if err != nil {
		return nil, err
	}
	if len(missingSubjects(info.Config.Subjects, required)) == 0 {
		return info, nil
	}

	info, err = readStreamInfo(client, stream)
	if err != nil {
		return nil, err
	}
	config := info.Config
	config.Name = stream
	missing := missingSubjects(config.Subjects, required)
	if len(missing) == 0 {
		return info, nil
	}

	config.Subjects = append(append([]string(nil), config.Subjects...), missing...)
	updated, err := client.UpdateStream(&config)
	if err != nil {
		return nil, fmt.Errorf("stream %q: add subjects %s: %w", stream, strings.Join(missing, ", "), err)
	}
	return updated, nil
}

func missingSubjects(existing, required []string) []string {
	seen := make(map[string]struct{}, len(existing)+len(required))
	for _, subject := range existing {
		seen[subject] = struct{}{}
	}

	missing := make([]string, 0, len(required))
	for _, subject := range required {
		if _, ok := seen[subject]; ok {
			continue
		}
		seen[subject] = struct{}{}
		missing = append(missing, subject)
	}
	return missing
}

func sortedPatterns(cfg *config.Config) []string {
	patterns := make([]string, 0, len(cfg.Triggers))
	for pattern := range cfg.Triggers {
		patterns = append(patterns, pattern)
	}
	sort.Strings(patterns)
	return patterns
}

func addSubject(seen map[string]struct{}, subject string) {
	if subject == "" {
		return
	}
	seen[subject] = struct{}{}
}
