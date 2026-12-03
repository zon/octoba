package work

import (
	"bytes"
	"encoding/json"
	"strconv"
	"strings"

	"github.com/zon/octoba/internal/config"
)

// resolveConfig returns a copy of work with command, args, and output defaults resolved.
func resolveConfig(work Config, source Source) Config {
	resolved := work
	resolved.Command = resolveValues(work.Command, source)
	resolved.Args = resolveValues(work.Args, source)
	resolved.Out = make([]config.Output, len(work.Out))
	copy(resolved.Out, work.Out)
	for index := range resolved.Out {
		resolved.Out[index].Default = resolveMapping(resolved.Out[index].Default, source)
	}
	return resolved
}

func resolveValues(values []string, source Source) []string {
	resolved := make([]string, len(values))
	for index, value := range values {
		resolved[index] = resolveMapping(value, source)
	}
	return resolved
}

// resolveMapping replaces every input mapping in value with its source value.
func resolveMapping(value string, source Source) string {
	var resolved strings.Builder
	resolved.Grow(len(value))

	for {
		start := strings.Index(value, "{{")
		if start < 0 {
			resolved.WriteString(value)
			return resolved.String()
		}
		end := strings.Index(value[start+2:], "}}")
		if end < 0 {
			resolved.WriteString(value)
			return resolved.String()
		}
		end += start + 2

		resolved.WriteString(value[:start])
		resolved.WriteString(mappingValue(strings.TrimSpace(value[start+2:end]), source))
		value = value[end+2:]
	}
}

func mappingValue(mapping string, source Source) string {
	switch {
	case mapping == "subject":
		return source.Subject
	case strings.HasPrefix(mapping, "header."):
		return headerValue(source.Headers, mapping[len("header."):])
	case strings.HasPrefix(mapping, "body."):
		value, ok := bodyValue(source.Body, mapping[len("body."):])
		if !ok {
			return ""
		}
		return renderValue(value)
	default:
		return ""
	}
}

func headerValue(headers map[string][]string, name string) string {
	values, ok := headers[name]
	if !ok {
		for key, candidate := range headers {
			if strings.EqualFold(key, name) {
				values = candidate
				ok = true
				break
			}
		}
	}
	if !ok || len(values) == 0 {
		return ""
	}
	return values[0]
}

func bodyValue(body []byte, path string) (any, bool) {
	if path == "" {
		return nil, false
	}

	decoder := json.NewDecoder(bytes.NewReader(body))
	decoder.UseNumber()
	var value any
	if err := decoder.Decode(&value); err != nil {
		return nil, false
	}

	for _, token := range strings.Split(path, ".") {
		switch current := value.(type) {
		case map[string]any:
			next, ok := current[token]
			if !ok {
				return nil, false
			}
			value = next
		case []any:
			index, err := strconv.Atoi(token)
			if err != nil || index < 0 || index >= len(current) {
				return nil, false
			}
			value = current[index]
		default:
			return nil, false
		}
	}
	return value, true
}

func renderValue(value any) string {
	switch value := value.(type) {
	case nil:
		return ""
	case string:
		return value
	case json.Number:
		return value.String()
	case bool:
		return strconv.FormatBool(value)
	case float64:
		return strconv.FormatFloat(value, 'f', -1, 64)
	default:
		data, err := json.Marshal(value)
		if err != nil {
			return ""
		}
		return string(data)
	}
}
