package work

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"path/filepath"
	"strings"
	"time"

	"github.com/nats-io/nats.go"
)

// Args are the values a Workflow passes to a work step. A trigger fills the
// source fields. A schedule fills Run instead.
type Args struct {
	Run       string
	Stream    string
	Epoch     string
	Sequence  uint64
	Subject   string
	Namespace string
	Name      string
	Retry     int
}

// Source is the fetched source message and its stream epoch.
type Source struct {
	Stream   string
	Epoch    string
	Subject  string
	Sequence uint64
	Headers  nats.Header
	Body     []byte
	Created  time.Time
}

// Input is one file a work step writes before it runs.
type Input struct {
	Path string
	Data []byte
}

// Plan is the input a work step writes before it runs and the outputs it reads
// after the command succeeds.
type Plan struct {
	Args     Args
	Config   Config
	Settings Settings
	Source   Source
	Inputs   []Input
	Outputs  []Output
}

// InputFailure reports that the source message could not be used.
type InputFailure struct {
	Err error
}

// Error returns the input failure text.
func (e *InputFailure) Error() string {
	if e == nil || e.Err == nil {
		return "work input failed"
	}
	return e.Err.Error()
}

// Unwrap returns the underlying input failure.
func (e *InputFailure) Unwrap() error {
	if e == nil {
		return nil
	}
	return e.Err
}

// ExitCode is 3 because Argo does not retry a missing or stale source message.
func (e *InputFailure) ExitCode() int {
	return 3
}

func inputFailure(format string, values ...any) error {
	return &InputFailure{Err: fmt.Errorf(format, values...)}
}

// FetchSource reads the source message and the live stream creation time.
func FetchSource(ctx context.Context, jetstream JetStream, args Args) (Source, error) {
	source := Source{
		Stream:   args.Stream,
		Epoch:    args.Epoch,
		Subject:  args.Subject,
		Sequence: args.Sequence,
	}
	if jetstream == nil {
		return source, inputFailure("fetch message %d from stream %q: JetStream client is nil", args.Sequence, args.Stream)
	}

	message, err := jetstream.GetMsg(args.Stream, args.Sequence, nats.Context(ctx))
	if err != nil {
		return source, sourceFailure(err, "fetch message %d from stream %q", args.Sequence, args.Stream)
	}
	if message == nil {
		return source, inputFailure("fetch message %d from stream %q: message not found", args.Sequence, args.Stream)
	}

	source.Headers = sourceHeaders(message.Header)
	source.Body = append([]byte(nil), message.Data...)

	info, err := jetstream.StreamInfo(args.Stream, nats.Context(ctx))
	if err != nil {
		return source, sourceFailure(err, "read stream %q", args.Stream)
	}
	if info == nil {
		return source, inputFailure("read stream %q: no stream info", args.Stream)
	}

	source.Created = info.Created
	return source, nil
}

func sourceFailure(err error, format string, values ...any) error {
	values = append(values, err)
	if natsUnavailable(err) {
		return fmt.Errorf(format+" over NATS: %w", values...)
	}
	return inputFailure(format+": %w", values...)
}

func natsUnavailable(err error) bool {
	if err == nil {
		return false
	}
	if errors.Is(err, context.Canceled) || errors.Is(err, context.DeadlineExceeded) {
		return true
	}
	for _, target := range []error{
		nats.ErrConnectionClosed,
		nats.ErrConnectionDraining,
		nats.ErrConnectionReconnecting,
		nats.ErrDisconnected,
		nats.ErrTimeout,
		nats.ErrNoResponders,
		nats.ErrNoServers,
		nats.ErrReconnectBufExceeded,
		nats.ErrStaleConnection,
		nats.ErrAuthorization,
		nats.ErrAuthExpired,
		nats.ErrAuthRevoked,
		nats.ErrPermissionViolation,
		nats.ErrNoStreamResponse,
		nats.ErrFetchDisconnected,
		nats.ErrJetStreamNotEnabled,
		nats.ErrJetStreamNotEnabledForAccount,
	} {
		if errors.Is(err, target) {
			return true
		}
	}
	var apiError *nats.APIError
	return errors.As(err, &apiError) && apiError.Code >= 500
}

func sourceHeaders(headers nats.Header) nats.Header {
	source := make(nats.Header, len(headers))
	for key, values := range headers {
		if strings.HasPrefix(strings.ToLower(key), "nats-") {
			continue
		}
		source[key] = append([]string(nil), values...)
	}
	return source
}

// BuildPlan checks the stream epoch and prepares the input files. A schedule
// has no source message, so it skips both and returns an unresolved plan.
func BuildPlan(args Args, work Config, settings Settings, source Source, inputDir string) (*Plan, error) {
	if work.Cron != "" {
		return BuildSchedulePlan(args, work, settings), nil
	}

	if !sameStreamEpoch(args.Epoch, source.Created) {
		return nil, inputFailure(
			"stream %q epoch %q does not match the live stream creation time %q",
			args.Stream,
			args.Epoch,
			source.Created.UTC().Format(time.RFC3339),
		)
	}

	if inputDir == "" {
		inputDir = InputDir
	}
	if err := validateInputSchema(work, args, source); err != nil {
		return nil, err
	}
	headers, err := json.Marshal(sourceHeaders(source.Headers))
	if err != nil {
		return nil, fmt.Errorf("encode message headers: %w", err)
	}

	return &Plan{
		Args:     args,
		Config:   resolveConfig(work, source),
		Settings: settings,
		Source:   source,
		Inputs: []Input{
			{Path: filepath.Join(inputDir, bodyFileName), Data: append([]byte(nil), source.Body...)},
			{Path: filepath.Join(inputDir, headersFileName), Data: headers},
		},
	}, nil
}

func sameStreamEpoch(recorded string, created time.Time) bool {
	parsed, err := time.Parse(time.RFC3339, recorded)
	if err != nil {
		return false
	}
	return parsed.UTC().Format(time.RFC3339) == created.UTC().Format(time.RFC3339)
}

// InputExitCode reports whether an error is a source input failure.
func InputExitCode(err error) bool {
	var failure *InputFailure
	return errors.As(err, &failure)
}
