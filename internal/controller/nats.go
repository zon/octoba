package controller

import (
	"github.com/nats-io/nats.go"
	"github.com/zon/octoba/internal/apply"
	"github.com/zon/octoba/internal/dispatcher"
)

// natsStream is the controller's NATS connection. It exposes the stream,
// consumer, message, and publisher operations the dispatch service needs.
type natsStream struct {
	conn      *nats.Conn
	jetstream nats.JetStreamContext
}

var (
	_ ConsumerClient              = (*natsStream)(nil)
	_ MessageStream               = (*natsStream)(nil)
	_ dispatcher.MessagePublisher = (*natsStream)(nil)
)

func (s *natsStream) StreamInfo(name string, options ...nats.JSOpt) (*nats.StreamInfo, error) {
	return s.jetstream.StreamInfo(name, options...)
}

func (s *natsStream) UpdateStream(
	config *nats.StreamConfig,
	options ...nats.JSOpt,
) (*nats.StreamInfo, error) {
	return s.jetstream.UpdateStream(config, options...)
}

func (s *natsStream) ConsumerInfo(
	stream string,
	consumer string,
	options ...nats.JSOpt,
) (*nats.ConsumerInfo, error) {
	return s.jetstream.ConsumerInfo(stream, consumer, options...)
}

func (s *natsStream) ConsumerNames(stream string, options ...nats.JSOpt) <-chan string {
	return s.jetstream.ConsumerNames(stream, options...)
}

func (s *natsStream) AddConsumer(
	stream string,
	config *nats.ConsumerConfig,
	options ...nats.JSOpt,
) (*nats.ConsumerInfo, error) {
	return s.jetstream.AddConsumer(stream, config, options...)
}

func (s *natsStream) DeleteConsumer(stream, consumer string, options ...nats.JSOpt) error {
	return s.jetstream.DeleteConsumer(stream, consumer, options...)
}

func (s *natsStream) PullSubscribe(
	subject string,
	durable string,
	options ...nats.SubOpt,
) (dispatcher.PullSubscription, error) {
	return s.jetstream.PullSubscribe(subject, durable, options...)
}

func (s *natsStream) PublishMsg(
	message *nats.Msg,
	options ...nats.PubOpt,
) (*nats.PubAck, error) {
	return s.jetstream.PublishMsg(message, options...)
}

func (s *natsStream) MaxPayload() int64 {
	if s == nil || s.conn == nil {
		return 0
	}
	return s.conn.MaxPayload()
}

func (s *natsStream) Close() {
	if s == nil || s.conn == nil {
		return
	}
	s.conn.Close()
}

// natsStreamClient adapts the dispatch connection to the stream update client,
// whose StreamInfo has no JetStream options.
type natsStreamClient struct {
	*natsStream
}

var _ apply.StreamClient = (*natsStreamClient)(nil)

func (s *natsStreamClient) StreamInfo(name string) (*nats.StreamInfo, error) {
	return s.jetstream.StreamInfo(name)
}
