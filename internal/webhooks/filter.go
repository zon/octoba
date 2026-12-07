package webhooks

import (
	"encoding/json"
	"strings"
)

// matchesFilters reports whether a payload passes every required filter and no
// rejected filter.
func matchesFilters(filters Filters, body []byte) bool {
	if len(filters.Require) == 0 && len(filters.Reject) == 0 {
		return true
	}

	var payload any
	if err := json.Unmarshal(body, &payload); err != nil {
		return false
	}

	for _, filter := range filters.Require {
		if !matchesFilter(filter, payload) {
			return false
		}
	}
	for _, filter := range filters.Reject {
		if matchesFilter(filter, payload) {
			return false
		}
	}
	return true
}

// matchesFilter reports whether the property at the filter path is a string
// equal to one of the filter values.
func matchesFilter(filter Filter, payload any) bool {
	value, ok := filterProperty(payload, filter.Path)
	if !ok {
		return false
	}
	for _, candidate := range filter.Values {
		if value == candidate {
			return true
		}
	}
	return false
}

func filterProperty(payload any, path string) (string, bool) {
	current := payload
	for _, key := range strings.Split(path, ".") {
		object, ok := current.(map[string]any)
		if !ok {
			return "", false
		}
		current, ok = object[key]
		if !ok {
			return "", false
		}
	}
	value, ok := current.(string)
	return value, ok
}
