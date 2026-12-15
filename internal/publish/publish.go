// Package publish posts a Workflow that publishes one message to a trigger
// subject through the workflow output path.
package publish

import (
	"context"
	"fmt"
	"io"
	"math"
	"os"
	"sort"
	"strings"

	"github.com/zon/octoba/internal/apply"
	"github.com/zon/octoba/internal/bootstrap"
	"github.com/zon/octoba/internal/config"
	"github.com/zon/octoba/internal/subjects"
	"github.com/zon/octoba/internal/validate"
	"k8s.io/apimachinery/pkg/api/resource"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/client-go/dynamic"
	"k8s.io/client-go/kubernetes"
)

const standardInput = "standard input"

// Args identify the namespace, subject, and input a publish checks.
type Args struct {
	Namespace string
	Subject   string
	File      string
}

// Filesystem opens a publish input file.
type Filesystem interface {
	Open(name string) (io.ReadCloser, error)
}

// OSFilesystem opens files on the local filesystem.
type OSFilesystem struct{}

// Open opens one local file.
func (OSFilesystem) Open(name string) (io.ReadCloser, error) {
	return os.Open(name)
}

// Runtime holds the dependencies a publish loads or replaces.
type Runtime struct {
	Client     kubernetes.Interface
	Dynamic    dynamic.Interface
	Filesystem Filesystem
	Stdin      io.Reader
}

func (r Runtime) withDefaults() Runtime {
	if r.Filesystem == nil {
		r.Filesystem = OSFilesystem{}
	}
	if r.Stdin == nil {
		r.Stdin = os.Stdin
	}
	return r
}

type matchedTrigger struct {
	config  *apply.OctobaConfig
	trigger *apply.OctobaTrigger
}

// Run checks the subject and payload, then posts a Workflow that publishes
// the message to the subject.
func Run(args Args, runtime Runtime) error {
	return RunContext(context.Background(), args, runtime)
}

// RunContext checks the subject and payload, then posts a Workflow that
// publishes the message to the subject.
func RunContext(ctx context.Context, args Args, runtime Runtime) error {
	runtime = runtime.withDefaults()

	if strings.TrimSpace(args.Namespace) == "" {
		return fmt.Errorf("publish: namespace is required")
	}
	if err := validate.ValidateSubject(args.Subject); err != nil {
		return err
	}
	if runtime.Dynamic == nil {
		return fmt.Errorf("publish subject %q: dynamic Kubernetes client is nil", args.Subject)
	}
	if runtime.Client == nil {
		return fmt.Errorf("publish subject %q: Kubernetes client is nil", args.Subject)
	}

	configs, err := apply.NewOctobaConfigStore(runtime.Dynamic).List(ctx, args.Namespace)
	if err != nil {
		return err
	}
	matches, err := matchingTriggers(args.Namespace, configs, args.Subject)
	if err != nil {
		return err
	}
	selected, err := selectMatch(args.Subject, matches)
	if err != nil {
		return err
	}
	if err := checkInputSchema(args.Subject, matches); err != nil {
		return err
	}

	cluster, err := apply.LoadClusterConfig(
		ctx,
		runtime.Client.CoreV1().ConfigMaps(selected.config.Spec.OctobaNamespace),
		selected.config.Spec.OctobaNamespace,
	)
	if err != nil {
		return err
	}
	limit, err := payloadLimit(cluster)
	if err != nil {
		return err
	}

	data, source, err := readInput(args, runtime, limit)
	if err != nil {
		return err
	}
	if err := checkInputPayload(args.Subject, matches, data); err != nil {
		return err
	}
	if err := checkPayloadLimit(args.Subject, source, data, limit); err != nil {
		return err
	}

	workflow, err := renderWorkflow(args, selected, cluster, data)
	if err != nil {
		return err
	}
	if _, err := runtime.Dynamic.Resource(workflowResource).
		Namespace(args.Namespace).
		Create(ctx, workflow, metav1.CreateOptions{}); err != nil {
		return fmt.Errorf(
			"create publish Workflow in namespace %q: %w",
			args.Namespace,
			err,
		)
	}
	return nil
}

func matchingTriggers(namespace string, configs []*apply.OctobaConfig, subject string) ([]matchedTrigger, error) {
	sorted := append([]*apply.OctobaConfig(nil), configs...)
	sort.SliceStable(sorted, func(i, j int) bool {
		if sorted[i].Namespace != sorted[j].Namespace {
			return sorted[i].Namespace < sorted[j].Namespace
		}
		return sorted[i].Name < sorted[j].Name
	})

	var matches []matchedTrigger
	for _, cfg := range sorted {
		if cfg == nil {
			continue
		}
		for index := range cfg.Spec.Triggers {
			trigger := &cfg.Spec.Triggers[index]
			for _, pattern := range trigger.Subjects {
				if !subjects.Match(pattern, subject) {
					continue
				}
				matches = append(matches, matchedTrigger{config: cfg, trigger: trigger})
				break
			}
		}
	}
	if len(matches) == 0 {
		return nil, fmt.Errorf(
			"publish subject %q: no trigger in namespace %q matches",
			subject,
			namespace,
		)
	}
	return matches, nil
}

func selectMatch(subject string, matches []matchedTrigger) (matchedTrigger, error) {
	selected := matches[0]
	selectedImage, err := workflowImage(subject, selected)
	if err != nil {
		return matchedTrigger{}, err
	}
	for _, match := range matches[1:] {
		if match.config.Spec.OctobaNamespace != selected.config.Spec.OctobaNamespace {
			return matchedTrigger{}, fmt.Errorf(
				"publish subject %q: matching configs %q and %q set different octobaNamespace values",
				subject,
				selected.config.Name,
				match.config.Name,
			)
		}
		image, err := workflowImage(subject, match)
		if err != nil {
			return matchedTrigger{}, err
		}
		if image != selectedImage {
			return matchedTrigger{}, fmt.Errorf(
				"publish subject %q: matching configs %q and %q set different publishImage values",
				subject,
				selected.config.Name,
				match.config.Name,
			)
		}
	}
	return selected, nil
}

func checkInputSchema(subject string, matches []matchedTrigger) error {
	for _, match := range matches {
		trigger := match.trigger
		if trigger.Input == nil || trigger.Input.Schema == "" {
			continue
		}
		return fmt.Errorf(
			"publish subject %q: trigger %q requires an input with schema %q; input schemas are not validated by publish",
			subject,
			trigger.Name,
			trigger.Input.Schema,
		)
	}
	return nil
}

func checkInputPayload(subject string, matches []matchedTrigger, data []byte) error {
	if len(data) > 0 {
		return nil
	}
	for _, match := range matches {
		trigger := match.trigger
		if trigger.Input == nil {
			continue
		}
		return fmt.Errorf(
			"publish subject %q: trigger %q requires an input",
			subject,
			trigger.Name,
		)
	}
	return nil
}

func payloadLimit(cluster *apply.ClusterConfig) (int64, error) {
	if cluster == nil || strings.TrimSpace(cluster.Limits.NATSPayload) == "" {
		return 0, nil
	}
	limit, err := resource.ParseQuantity(cluster.Limits.NATSPayload)
	if err != nil || limit.Sign() <= 0 {
		return 0, fmt.Errorf(
			"cluster config limits.natsPayload: invalid quantity %q",
			cluster.Limits.NATSPayload,
		)
	}
	return limit.Value(), nil
}

func checkPayloadLimit(subject string, source string, data []byte, limit int64) error {
	if limit <= 0 {
		return nil
	}
	if int64(len(data)) > limit {
		return fmt.Errorf(
			"publish %s for subject %q: %d bytes exceeds the NATS payload limit of %d bytes",
			source,
			subject,
			len(data),
			limit,
		)
	}
	return nil
}

func readInput(args Args, runtime Runtime, limit int64) ([]byte, string, error) {
	switch args.File {
	case "":
		return nil, "empty payload", nil
	case "-":
		data, err := readLimited(runtime.Stdin, limit)
		if err != nil {
			return nil, standardInput, fmt.Errorf("read %s: %w", standardInput, err)
		}
		return data, standardInput, nil
	default:
		file, err := runtime.Filesystem.Open(args.File)
		if err != nil {
			return nil, args.File, fmt.Errorf("read file %q: %w", args.File, err)
		}
		defer file.Close()
		data, err := readLimited(file, limit)
		if err != nil {
			return nil, args.File, fmt.Errorf("read file %q: %w", args.File, err)
		}
		return data, fmt.Sprintf("file %q", args.File), nil
	}
}

func readLimited(reader io.Reader, limit int64) ([]byte, error) {
	if limit > 0 && limit < math.MaxInt64 {
		reader = io.LimitReader(reader, limit+1)
	}
	return io.ReadAll(reader)
}

func workflowImage(subject string, match matchedTrigger) (string, error) {
	image := match.config.Spec.PublishImage
	if image == nil {
		image = config.DefaultPublishImage()
	}
	if image == nil || strings.TrimSpace(image.Repository) == "" {
		return "", fmt.Errorf(
			"publish subject %q: OctobaConfig %q has no publishImage",
			subject,
			match.config.Name,
		)
	}
	if image.Tag == "" {
		return image.Repository, nil
	}
	return image.Repository + ":" + image.Tag, nil
}

func publishEnvironment(subject string, cluster *apply.ClusterConfig, payload []byte) []any {
	return []any{
		envVar(bootstrap.EnvNATSURL, cluster.NATS.URL),
		envVar(bootstrap.EnvNATSSecret, apply.NATSSecretName),
		envVar(bootstrap.EnvNATSAuth, string(cluster.NATS.Auth)),
		envVar(bootstrap.EnvNATSTLS, fmt.Sprint(cluster.NATS.TLS)),
		envVar(bootstrap.EnvNATSStream, cluster.NATS.Stream),
		envVar(bootstrap.EnvNATSMaxPayload, cluster.Limits.NATSPayload),
		envVar(bootstrap.EnvDispatchAttempts, fmt.Sprint(cluster.Limits.DispatchAttempts)),
		envVar(bootstrap.EnvDispatchTimeout, cluster.Limits.DispatchTimeout),
		envVar(bootstrap.EnvWorkflowTTL, cluster.Limits.WorkflowTTL),
		envVar(SubjectEnv, subject),
		envVar(PayloadEnv, encodePayload(payload)),
	}
}

func envVar(name, value string) map[string]any {
	return map[string]any{"name": name, "value": value}
}
