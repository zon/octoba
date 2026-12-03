package work

import (
	"context"
	"fmt"
)

// Executor performs the side effects for a work plan.
type Executor struct {
	Filesystem Filesystem
	Clock      Clock
	Runner     Runner
}

// Execute writes every input file in order.
func (e *Executor) Execute(ctx context.Context, plan *Plan) error {
	if plan == nil {
		return fmt.Errorf("execute work plan: plan is nil")
	}

	filesystem := e.Filesystem
	if filesystem == nil {
		filesystem = OSFilesystem{}
	}
	for _, input := range plan.Inputs {
		if err := filesystem.WriteFile(input.Path, input.Data, 0o644); err != nil {
			return fmt.Errorf("write input file %q: %w", input.Path, err)
		}
	}
	return nil
}
