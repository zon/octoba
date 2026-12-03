package cli

import (
	"context"

	"github.com/zon/octoba/internal/work"
)

// WorkCmd runs one workflow step.
type WorkCmd struct {
	Stream    string `arg:"" help:"Source stream name."`
	Epoch     string `arg:"" help:"Stream epoch."`
	Sequence  uint64 `arg:"" help:"Source message sequence."`
	Subject   string `arg:"" help:"Source message subject."`
	Namespace string `arg:"" help:"Target namespace."`
	Name      string `arg:"" help:"Configured workflow name."`
	Retry     int    `arg:"" help:"Retry number starting at zero."`
}

func (c *WorkCmd) Run() error {
	return runWork(context.Background(), work.Args{
		Stream:    c.Stream,
		Epoch:     c.Epoch,
		Sequence:  c.Sequence,
		Subject:   c.Subject,
		Namespace: c.Namespace,
		Name:      c.Name,
		Retry:     c.Retry,
	}, work.Runtime{})
}

var runWork = work.Run
