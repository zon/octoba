package work

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"strconv"
	"strings"

	"github.com/nats-io/nats.go"
)

func publishOutput(ctx context.Context, publisher MessagePublisher, plan *Plan, output Output) error {
	if publisher == nil {
		return fmt.Errorf("publish output %q over NATS: publisher is nil", output.Subject)
	}

	message := &nats.Msg{
		Subject: output.Subject,
		Header: nats.Header{
			nats.MsgIdHdr: {outputMessageID(plan.Source, plan.Args, output.Subject)},
		},
		Data: output.Data,
	}
	if _, err := publisher.PublishMsg(message, nats.Context(ctx)); err != nil {
		return fmt.Errorf("publish output %q over NATS: %w", output.Subject, err)
	}
	return nil
}

func outputMessageID(source Source, args Args, subject string) string {
	if args.Run != "" {
		return messageID(args.Run, args.Namespace, args.Name, subject)
	}

	stream := source.Stream
	if stream == "" {
		stream = args.Stream
	}
	epoch := source.Epoch
	if epoch == "" {
		epoch = args.Epoch
	}
	sequence := source.Sequence
	if sequence == 0 {
		sequence = args.Sequence
	}

	return messageID(
		stream,
		epoch,
		strconv.FormatUint(sequence, 10),
		args.Namespace,
		args.Name,
		subject,
	)
}

func messageID(values ...string) string {
	sum := sha256.Sum256([]byte(strings.Join(values, "\x00")))
	return hex.EncodeToString(sum[:])
}
