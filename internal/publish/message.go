package publish

import (
	"context"
	"fmt"
	"os"

	"github.com/nats-io/nats.go"
	"github.com/zon/octoba/internal/validate"
	"github.com/zon/octoba/internal/work"
	corev1 "k8s.io/api/core/v1"
)

// MessageClient publishes one NATS message and closes its connection.
type MessageClient interface {
	work.MessagePublisher
	Close()
}

// MessageRuntime holds the dependencies an in-workflow publish loads or
// replaces.
type MessageRuntime struct {
	Getenv        func(string) string
	CredentialDir string
	Connect       func(context.Context, work.Settings, *corev1.Secret) (MessageClient, error)
}

func (r MessageRuntime) withDefaults() MessageRuntime {
	if r.Getenv == nil {
		r.Getenv = os.Getenv
	}
	if r.CredentialDir == "" {
		r.CredentialDir = work.CredentialDir
	}
	if r.Connect == nil {
		r.Connect = func(ctx context.Context, settings work.Settings, secret *corev1.Secret) (MessageClient, error) {
			client, err := work.ConnectContext(ctx, settings, secret)
			if err != nil {
				return nil, err
			}
			return workClient{Client: client}, nil
		}
	}
	return r
}

type workClient struct {
	*work.Client
}

func (c workClient) PublishMsg(message *nats.Msg, options ...nats.PubOpt) (*nats.PubAck, error) {
	if c.Client == nil {
		return nil, fmt.Errorf("NATS client is nil")
	}
	return c.Client.Publisher.PublishMsg(message, options...)
}

// RunMessage decodes a payload and publishes the message to the subject.
func RunMessage(ctx context.Context, subject, encodedPayload string, runtime MessageRuntime) error {
	data, err := decodePayload(encodedPayload)
	if err != nil {
		return err
	}
	return Send(ctx, subject, data, runtime)
}

// Send publishes a raw message to the subject over NATS.
func Send(ctx context.Context, subject string, data []byte, runtime MessageRuntime) error {
	runtime = runtime.withDefaults()
	if err := validate.ValidateSubject(subject); err != nil {
		return err
	}

	settings, err := work.LoadSettings(runtime.Getenv)
	if err != nil {
		return err
	}
	secret, err := work.LoadCredentials(runtime.CredentialDir, settings.Auth, settings.TLS)
	if err != nil {
		return err
	}
	client, err := runtime.Connect(ctx, settings, secret)
	if err != nil {
		return fmt.Errorf("publish message to subject %q: connect to NATS: %w", subject, err)
	}
	if client == nil {
		return fmt.Errorf("publish message to subject %q: NATS client is nil", subject)
	}
	defer client.Close()

	if _, err := client.PublishMsg(&nats.Msg{Subject: subject, Data: data}, nats.Context(ctx)); err != nil {
		return fmt.Errorf("publish message to subject %q: %w", subject, err)
	}
	return nil
}
