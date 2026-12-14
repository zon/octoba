package cli

import "github.com/zon/octoba/internal/validate"

// ValidateCmd validates an output before publishing it.
type ValidateCmd struct {
	Subject string `arg:"" help:"Literal NATS subject."`
	File    string `arg:"" optional:"" help:"File to read, or standard input when absent or -."`
}

func (c *ValidateCmd) Run() error {
	return runValidate(validate.Args{Subject: c.Subject, File: c.File}, validate.Runtime{})
}

var runValidate = validate.Run
