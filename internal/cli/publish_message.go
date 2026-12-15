package cli

import (
	"context"
	"fmt"
	"os"

	"github.com/zon/octoba/internal/publish"
)

// PublishMessageCmd publishes one message inside a publish Workflow.
type PublishMessageCmd struct {
	Subject string `arg:"" help:"Literal NATS subject."`
}

func (c *PublishMessageCmd) Run() error {
	path := os.Getenv(publish.PayloadFileEnv)
	if path == "" {
		return fmt.Errorf("publish-message: %s is required", publish.PayloadFileEnv)
	}
	data, err := os.ReadFile(path)
	if err != nil {
		return fmt.Errorf("read publish payload %q: %w", path, err)
	}
	return runPublishMessage(
		context.Background(),
		c.Subject,
		data,
		publish.MessageRuntime{},
	)
}

var runPublishMessage = publish.RunMessage
