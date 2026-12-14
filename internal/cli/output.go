package cli

import "github.com/zon/octoba/internal/publish"

// OutputCmd checks an output and writes its file before publishing it.
type OutputCmd struct {
	Subject string `arg:"" help:"Literal NATS subject."`
	File    string `arg:"" optional:"" help:"File to read, or standard input when absent or -."`
}

func (c *OutputCmd) Run() error {
	return runOutput(publish.Args{Subject: c.Subject, File: c.File}, publish.Runtime{})
}

var runOutput = publish.Run
