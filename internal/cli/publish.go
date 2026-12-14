package cli

import "github.com/zon/octoba/internal/publish"

// PublishCmd checks an output and writes its file before publishing it.
type PublishCmd struct {
	Subject string `arg:"" help:"Literal NATS subject."`
	File    string `arg:"" optional:"" help:"File to read, or standard input when absent or -."`
}

func (c *PublishCmd) Run() error {
	return runPublish(publish.Args{Subject: c.Subject, File: c.File}, publish.Runtime{})
}

var runPublish = publish.Run
