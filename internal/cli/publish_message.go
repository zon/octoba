package cli

import (
	"context"
	"os"

	"github.com/zon/octoba/internal/publish"
)

// PublishMessageCmd publishes one message inside a publish Workflow.
type PublishMessageCmd struct {
	Subject string `arg:"" help:"Literal NATS subject."`
}

func (c *PublishMessageCmd) Run() error {
	return runPublishMessage(
		context.Background(),
		c.Subject,
		os.Getenv(publish.PayloadEnv),
		publish.MessageRuntime{},
	)
}

var runPublishMessage = publish.RunMessage
