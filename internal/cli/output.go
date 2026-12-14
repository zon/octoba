package cli

import "github.com/zon/octoba/internal/output"

// OutputCmd checks an output and writes its file before publishing it.
type OutputCmd struct {
	Subject string `arg:"" help:"Literal NATS subject."`
	File    string `arg:"" optional:"" help:"File to read, or standard input when absent or -."`
}

func (c *OutputCmd) Run() error {
	return runOutput(output.Args{Subject: c.Subject, File: c.File}, output.Runtime{})
}

var runOutput = output.Run
