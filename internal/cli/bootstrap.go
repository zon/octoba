package cli

import (
	"fmt"
	"strconv"
	"strings"
	"time"

	"k8s.io/apimachinery/pkg/api/resource"
)

// BootstrapCmd creates the cluster-wide Octoba resources.
type BootstrapCmd struct {
	Context          string `help:"Target this Kubernetes context."`
	Namespace        string `short:"n" default:"octoba" help:"Target this Kubernetes namespace."`
	NATSURL          string `name:"nats-url" required:"" help:"NATS URL."`
	NATSSecret       string `name:"nats-secret" default:"nats" help:"Existing Secret holding NATS credentials and TLS files."`
	NATSStream       string `name:"nats-stream" default:"octoba" help:"Name of the JetStream stream carrying application messages."`
	NATSMaxPayload   string `name:"nats-max-payload" help:"NATS maximum message payload. Defaults to the server value."`
	DispatchAttempts string `name:"dispatch-attempts" default:"5" help:"Dispatch attempt limit."`
	DispatchTimeout  string `name:"dispatch-timeout" default:"1h" help:"Terminal deadline for dispatch."`
	WorkflowTTL      string `name:"workflow-ttl" default:"168h" help:"Workflow retention after completion."`
	ImageRepository  string `name:"image-repository" required:"" help:"Dispatcher image repository."`
	ImageTag         string `name:"image-tag" required:"" help:"Dispatcher image tag."`
}

func (c *BootstrapCmd) Run() error {
	if _, err := c.options(); err != nil {
		return err
	}
	return notImplemented("bootstrap")
}

type bootstrapOptions struct {
	Context          string
	Namespace        string
	NATSURL          string
	NATSSecret       string
	NATSStream       string
	NATSMaxPayload   *resource.Quantity
	DispatchAttempts int
	DispatchTimeout  time.Duration
	WorkflowTTL      time.Duration
	ImageRepository  string
	ImageTag         string
}

func (c *BootstrapCmd) options() (bootstrapOptions, error) {
	options := bootstrapOptions{
		Context:         c.Context,
		Namespace:       c.Namespace,
		NATSURL:         c.NATSURL,
		NATSSecret:      c.NATSSecret,
		NATSStream:      c.NATSStream,
		ImageRepository: c.ImageRepository,
		ImageTag:        c.ImageTag,
	}

	for _, required := range []struct {
		flag  string
		value string
	}{
		{flag: "--namespace", value: options.Namespace},
		{flag: "--nats-url", value: options.NATSURL},
		{flag: "--nats-secret", value: options.NATSSecret},
		{flag: "--nats-stream", value: options.NATSStream},
		{flag: "--image-repository", value: options.ImageRepository},
		{flag: "--image-tag", value: options.ImageTag},
	} {
		if strings.TrimSpace(required.value) == "" {
			return bootstrapOptions{}, fmt.Errorf("%s: required", required.flag)
		}
	}

	payload, err := parseQuantity("--nats-max-payload", c.NATSMaxPayload)
	if err != nil {
		return bootstrapOptions{}, err
	}
	options.NATSMaxPayload = payload

	options.DispatchAttempts, err = parseCount("--dispatch-attempts", c.DispatchAttempts)
	if err != nil {
		return bootstrapOptions{}, err
	}

	options.DispatchTimeout, err = parseDuration("--dispatch-timeout", c.DispatchTimeout)
	if err != nil {
		return bootstrapOptions{}, err
	}

	options.WorkflowTTL, err = parseDuration("--workflow-ttl", c.WorkflowTTL)
	if err != nil {
		return bootstrapOptions{}, err
	}

	return options, nil
}

func parseCount(flag, value string) (int, error) {
	count, err := strconv.Atoi(value)
	if err != nil || count < 1 {
		return 0, fmt.Errorf("%s: invalid count %q", flag, value)
	}
	return count, nil
}

func parseDuration(flag, value string) (time.Duration, error) {
	duration, err := time.ParseDuration(value)
	if err != nil || duration <= 0 {
		return 0, fmt.Errorf("%s: invalid duration %q", flag, value)
	}
	return duration, nil
}

func parseQuantity(flag, value string) (*resource.Quantity, error) {
	if value == "" {
		return nil, nil
	}

	original := value
	value = strings.TrimSpace(value)
	// Kubernetes quantities use a lowercase k suffix, but NATS sizes commonly
	// spell kilobytes with an uppercase K.
	if strings.HasSuffix(value, "K") {
		value = strings.TrimSuffix(value, "K") + "k"
	}

	quantity, err := resource.ParseQuantity(value)
	if err != nil || quantity.Sign() <= 0 {
		return nil, fmt.Errorf("%s: invalid quantity %q", flag, original)
	}
	return &quantity, nil
}
