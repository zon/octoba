package work

import (
	"reflect"
	"testing"

	"github.com/zon/octoba/internal/config"
)

func TestBuildSchedulePlanSkipsInputsAndMapping(t *testing.T) {
	args := Args{
		Run:       "weekday-report-4k2p9",
		Namespace: "orders",
		Name:      "weekday-report",
		Retry:     2,
	}
	work := Config{
		Cron:     "0 9 * * 1-5",
		Command:  []string{"run", "{{body.order}}"},
		Args:     []string{"{{subject}}"},
		Out:      []config.Output{{Subject: "orders.done", Default: "{{subject}}"}},
		Attempts: 2,
	}

	plan := BuildSchedulePlan(args, work, Settings{Stream: "octoba"})

	if len(plan.Inputs) != 0 {
		t.Errorf("Inputs = %+v, want none", plan.Inputs)
	}
	if !reflect.DeepEqual(plan.Args, args) {
		t.Errorf("Args = %+v, want %+v", plan.Args, args)
	}
	if !reflect.DeepEqual(plan.Config.Command, work.Command) {
		t.Errorf("Command = %v, want %v", plan.Config.Command, work.Command)
	}
	if !reflect.DeepEqual(plan.Config.Args, work.Args) {
		t.Errorf("Config Args = %v, want %v", plan.Config.Args, work.Args)
	}
	if plan.Config.Out[0].Default != "{{subject}}" {
		t.Errorf("Out[0].Default = %q, want the unresolved mapping", plan.Config.Out[0].Default)
	}
	if !reflect.DeepEqual(plan.Source, Source{}) {
		t.Errorf("Source = %+v, want none", plan.Source)
	}
	if plan.Settings.Stream != "octoba" {
		t.Errorf("Settings.Stream = %q, want octoba", plan.Settings.Stream)
	}
}

func TestBuildPlanScheduleSkipsSource(t *testing.T) {
	args := Args{
		Run:       "weekday-report-4k2p9",
		Namespace: "orders",
		Name:      "weekday-report",
		Retry:     2,
	}

	plan, err := BuildPlan(args, Config{Cron: "0 9 * * 1-5"}, Settings{}, Source{}, "/inputs")
	if err != nil {
		t.Fatalf("BuildPlan() error = %v", err)
	}
	if len(plan.Inputs) != 0 {
		t.Errorf("Inputs = %+v, want none", plan.Inputs)
	}
	if plan.Args.Run != args.Run {
		t.Errorf("Run = %q, want %q", plan.Args.Run, args.Run)
	}
}
