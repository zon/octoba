package cli

import (
	"context"
	"fmt"
	"strconv"

	"github.com/zon/octoba/internal/work"
)

// WorkCmd runs one workflow step.
type WorkCmd struct {
	Args []string `arg:"" name:"args" help:"Step arguments."`
}

func (c *WorkCmd) Run() error {
	args, err := parseWorkArgs(c.Args)
	if err != nil {
		return err
	}
	return runWork(context.Background(), args, work.Runtime{})
}

func parseWorkArgs(values []string) (work.Args, error) {
	switch len(values) {
	case 4:
		retry, err := parseInt(values[3], "retry")
		if err != nil {
			return work.Args{}, err
		}
		return work.Args{
			Run:       values[0],
			Namespace: values[1],
			Name:      values[2],
			Retry:     retry,
		}, nil
	case 7:
		sequence, err := strconv.ParseUint(values[2], 10, 64)
		if err != nil {
			return work.Args{}, fmt.Errorf("work: invalid sequence %q", values[2])
		}
		retry, err := parseInt(values[6], "retry")
		if err != nil {
			return work.Args{}, err
		}
		return work.Args{
			Stream:    values[0],
			Epoch:     values[1],
			Sequence:  sequence,
			Subject:   values[3],
			Namespace: values[4],
			Name:      values[5],
			Retry:     retry,
		}, nil
	default:
		return work.Args{}, fmt.Errorf("work: expected 4 or 7 arguments, got %d", len(values))
	}
}

func parseInt(value, name string) (int, error) {
	parsed, err := strconv.ParseInt(value, 10, 64)
	if err != nil {
		return 0, fmt.Errorf("work: invalid %s %q", name, value)
	}
	return int(parsed), nil
}

var runWork = work.Run
