package config

import (
	"errors"
	"fmt"
	"strconv"
	"strings"
	"testing"
)

func TestLoadNormalizesScheduleName(t *testing.T) {
	tests := []struct {
		name string
		raw  string
		want string
	}{
		{name: "lowercase and separators", raw: "Weekly_Report!", want: "weekly-report"},
		{name: "leading and trailing separators", raw: "__Report.Hourly__", want: "report-hourly"},
		{name: "already normalized", raw: "weekday-report", want: "weekday-report"},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			root := t.TempDir()
			writeFile(t, root, ".octoba/config.yaml", "namespace: shop\nschedule:\n  \"@hourly\":\n    command: [run]\n    name: "+tt.raw+"\n")

			set, err := Load(root)
			if err != nil {
				t.Fatalf("Load() error = %v", err)
			}

			if got := set.Configs[0].Schedule["@hourly"].Name; got != tt.want {
				t.Errorf("schedule name = %q, want %q", got, tt.want)
			}
		})
	}
}

func TestLoadAcceptsScheduleNameAtLengthLimit(t *testing.T) {
	name := strings.Repeat("a", 52) + "!"
	root := t.TempDir()
	writeFile(t, root, ".octoba/config.yaml", "namespace: shop\nschedule:\n  \"@hourly\":\n    command: [run]\n    name: "+name+"\n")

	set, err := Load(root)
	if err != nil {
		t.Fatalf("Load() error = %v", err)
	}

	if got := len(set.Configs[0].Schedule["@hourly"].Name); got != 52 {
		t.Errorf("schedule name length = %d, want 52", got)
	}
}

func TestLoadRejectsInvalidScheduleName(t *testing.T) {
	tests := []struct {
		name     string
		value    string
		contains string
	}{
		{name: "beyond the limit", value: strings.Repeat("a", 53), contains: "52"},
		{name: "empty after normalization", value: "___", contains: "empty"},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			root := t.TempDir()
			writeFile(t, root, ".octoba/config.yaml", "namespace: shop\nschedule:\n  \"@hourly\":\n    command: [run]\n    name: "+tt.value+"\n")

			_, err := Load(root)
			if err == nil {
				t.Fatal("Load() error = nil, want an error")
			}

			var configErr *Error
			if !errors.As(err, &configErr) {
				t.Fatalf("Load() error = %T %v, want *Error", err, err)
			}
			if configErr.Field != "schedule.@hourly.name" {
				t.Errorf("error field = %q, want %q", configErr.Field, "schedule.@hourly.name")
			}
			if !strings.Contains(err.Error(), tt.contains) {
				t.Errorf("error %q does not contain %q", err, tt.contains)
			}
		})
	}
}

func TestLoadDefaultsScheduleName(t *testing.T) {
	tests := []struct {
		name       string
		expression string
		want       string
	}{
		{name: "descriptor", expression: "@hourly", want: "zon-octoba-1a2b3c4d-schedule-hourly"},
		{name: "standard expression", expression: "0 9 * * 1-5", want: "zon-octoba-1a2b3c4d-schedule-0-9-----1-5"},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			root := t.TempDir()
			writeFile(t, root, ".octoba/config.yaml", fmt.Sprintf("namespace: shop\nschedule:\n  %q:\n    command: [run]\n", tt.expression))

			set, err := Load(root, WithRepositoryIdentifier("zon-octoba-1a2b3c4d"))
			if err != nil {
				t.Fatalf("Load() error = %v", err)
			}

			if got := set.Configs[0].Schedule[tt.expression].Name; got != tt.want {
				t.Errorf("schedule name = %q, want %q", got, tt.want)
			}
		})
	}
}

func TestLoadTruncatesLongDefaultScheduleName(t *testing.T) {
	root := t.TempDir()
	expressionA := longCron(31)
	expressionB := longCron(30)
	writeFile(t, root, ".octoba/config.yaml", fmt.Sprintf(
		"namespace: shop\nschedule:\n  %q:\n    command: [run]\n  %q:\n    command: [sync]\n",
		expressionA,
		expressionB,
	))

	first, err := Load(root)
	if err != nil {
		t.Fatalf("first Load() error = %v", err)
	}
	second, err := Load(root)
	if err != nil {
		t.Fatalf("second Load() error = %v", err)
	}

	nameA := first.Configs[0].Schedule[expressionA].Name
	nameB := first.Configs[0].Schedule[expressionB].Name
	if len(nameA) > 52 {
		t.Errorf("schedule name length = %d, want at most 52", len(nameA))
	}
	if nameA != second.Configs[0].Schedule[expressionA].Name {
		t.Errorf("schedule name is not stable across loads: %q then %q", nameA, second.Configs[0].Schedule[expressionA].Name)
	}
	if nameA == nameB {
		t.Errorf("different cron expressions produced the same schedule name %q", nameA)
	}
}

func TestLoadRejectsScheduleNameCollision(t *testing.T) {
	tests := []struct {
		name       string
		identifier string
		config     string
		wantField  string
	}{
		{
			name:      "two schedules",
			config:    "namespace: shop\nschedule:\n  \"@daily\": {command: [run], name: Shared}\n  \"@hourly\": {command: [run], name: SHARED}\n",
			wantField: "schedule.@hourly.name",
		},
		{
			name:      "trigger and schedule",
			config:    "namespace: shop\ntriggers:\n  orders.created: {command: [run], name: shared}\nschedule:\n  \"@hourly\": {command: [run], name: SHARED}\n",
			wantField: "schedule.@hourly.name",
		},
		{
			name:      "default schedule and explicit trigger",
			config:    "namespace: shop\ntriggers:\n  orders.created: {command: [run], name: config-schedule-hourly}\nschedule:\n  \"@hourly\": {command: [run]}\n",
			wantField: "schedule.@hourly.name",
		},
		{
			name:       "default trigger and default schedule",
			identifier: "repo",
			config:     "namespace: shop\ntriggers:\n  schedule.hourly: {command: [run]}\nschedule:\n  \"@hourly\": {command: [run]}\n",
			wantField:  "schedule.@hourly.name",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			root := t.TempDir()
			writeFile(t, root, ".octoba/config.yaml", tt.config)

			options := []LoadOption(nil)
			if tt.identifier != "" {
				options = append(options, WithRepositoryIdentifier(tt.identifier))
			}
			_, err := Load(root, options...)
			if err == nil {
				t.Fatal("Load() error = nil, want an error")
			}

			var configErr *Error
			if !errors.As(err, &configErr) {
				t.Fatalf("Load() error = %T %v, want *Error", err, err)
			}
			if configErr.Field != tt.wantField {
				t.Errorf("error field = %q, want %q", configErr.Field, tt.wantField)
			}
			if !strings.Contains(err.Error(), "set an explicit name") {
				t.Errorf("error %q does not tell the user to set an explicit name", err)
			}
		})
	}
}

func longCron(limit int) string {
	values := make([]string, 0, limit)
	for value := 1; value <= limit; value++ {
		values = append(values, strconv.Itoa(value))
	}
	return "0 0 " + strings.Join(values, ",") + " * *"
}
