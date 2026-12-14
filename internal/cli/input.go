package cli

import "github.com/zon/octoba/internal/input"

// InputCmd prints the workflow input to standard output.
type InputCmd struct{}

func (c *InputCmd) Run() error {
	return runInput(input.Runtime{})
}

var runInput = input.Run
