package cli

import (
	"context"
	"os"

	"github.com/zon/octoba/internal/publish"
)

// PublishMessageCmd publishes one message inside a publish Workflow.
type PublishMessageCmd struct{}

func (c *PublishMessageCmd) Run() error {
	return runPublishMessage(
		context.Background(),
		os.Getenv(publish.SubjectEnv),
		os.Getenv(publish.PayloadEnv),
		publish.MessageRuntime{},
	)
}

var runPublishMessage = publish.RunMessage
