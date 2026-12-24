package work

import (
	"context"
	"io"
	"io/fs"
	"os"
	"time"

	"github.com/nats-io/nats.go"
)

// JetStream is the subset of the NATS JetStream client a work step uses.
type JetStream interface {
	GetMsg(stream string, sequence uint64, options ...nats.JSOpt) (*nats.RawStreamMsg, error)
	StreamInfo(name string, options ...nats.JSOpt) (*nats.StreamInfo, error)
}

// MessagePublisher publishes a message and waits for the stream to store it.
type MessagePublisher interface {
	PublishMsg(message *nats.Msg, options ...nats.PubOpt) (*nats.PubAck, error)
}

// Filesystem reads and writes the work step input files.
type Filesystem interface {
	ReadFile(name string) ([]byte, error)
	WriteFile(name string, data []byte, perm fs.FileMode) error
}

// Clock reads the current time.
type Clock interface {
	Now() time.Time
}

// Command is one child process a work step runs.
type Command struct {
	Name    string
	Args    []string
	Env     []string
	Dir     string
	Stdin   io.Reader
	Stdout  io.Writer
	Stderr  io.Writer
	Signals <-chan os.Signal
}

// Runner runs a work step command.
type Runner interface {
	Run(ctx context.Context, command Command) error
}

// OSFilesystem reads and writes files on the local filesystem.
type OSFilesystem struct{}

// MkdirAll creates a local directory and its parents.
func (OSFilesystem) MkdirAll(name string, perm fs.FileMode) error {
	return os.MkdirAll(name, perm)
}

// ReadFile reads one local file.
func (OSFilesystem) ReadFile(name string) ([]byte, error) {
	return os.ReadFile(name)
}

// WriteFile writes one local file.
func (OSFilesystem) WriteFile(name string, data []byte, perm fs.FileMode) error {
	return os.WriteFile(name, data, perm)
}

// SystemClock reads the system time.
type SystemClock struct{}

// Now returns the current time.
func (SystemClock) Now() time.Time {
	return time.Now()
}
