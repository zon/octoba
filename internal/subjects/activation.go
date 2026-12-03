package subjects

// Sequences maps each workflow name to the activation sequence of its subject patterns.
type Sequences map[string]map[string]uint64

// UpdateSequences returns the activation sequences after applying workflows.
// A pattern already active for the same workflow keeps its sequence. Every new
// or changed pattern starts at next.
func UpdateSequences(previous Sequences, workflows map[string][]string, next uint64) Sequences {
	updated := make(Sequences, len(workflows))

	for name, patterns := range workflows {
		active := make(map[string]uint64, len(patterns))
		for _, pattern := range patterns {
			sequence, ok := previous[name][pattern]
			if !ok {
				sequence = next
			}
			active[pattern] = sequence
		}
		updated[name] = active
	}

	return updated
}

// Triggers reports whether subject at sequence matches an active pattern.
func Triggers(patterns map[string]uint64, subject string, sequence uint64) bool {
	for pattern, activation := range patterns {
		if sequence >= activation && Match(pattern, subject) {
			return true
		}
	}
	return false
}
