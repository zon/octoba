package work

// BuildSchedulePlan builds the plan for a schedule step. A schedule has no
// source message, so it writes no input files and leaves input mappings
// unresolved.
func BuildSchedulePlan(args Args, work Config, settings Settings) *Plan {
	return &Plan{
		Args:     args,
		Config:   work,
		Settings: settings,
	}
}
