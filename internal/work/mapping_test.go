package work

import (
	"reflect"
	"testing"
	"time"

	"github.com/nats-io/nats.go"
	"github.com/zon/octoba/internal/config"
)

func TestResolveMapping(t *testing.T) {
	source := Source{
		Subject: "orders.created",
		Headers: nats.Header{
			"Tenant":     {"acme"},
			"X-Trace-Id": {"first", "second"},
			"Empty":      {},
		},
		Body: []byte(`{
			"order": 123,
			"ratio": 1.50,
			"paid": true,
			"customer": {"name": "Ada"},
			"items": [{"sku": "A"}, {"sku": "B"}]
		}`),
	}

	tests := []struct {
		name    string
		mapping string
		want    string
	}{
		{name: "subject", mapping: "{{subject}}", want: "orders.created"},
		{name: "header", mapping: "{{header.Tenant}}", want: "acme"},
		{name: "header without case sensitivity", mapping: "{{header.tEnAnT}}", want: "acme"},
		{name: "header first value", mapping: "{{header.x-trace-id}}", want: "first"},
		{name: "missing header", mapping: "{{header.absent}}", want: ""},
		{name: "empty header", mapping: "{{header.Empty}}", want: ""},
		{name: "body number", mapping: "{{body.order}}", want: "123"},
		{name: "body keeps number text", mapping: "{{body.ratio}}", want: "1.50"},
		{name: "body boolean", mapping: "{{body.paid}}", want: "true"},
		{name: "body string", mapping: "{{body.customer.name}}", want: "Ada"},
		{name: "body object", mapping: "{{body.customer}}", want: `{"name":"Ada"}`},
		{name: "body array", mapping: "{{body.items}}", want: `[{"sku":"A"},{"sku":"B"}]`},
		{name: "body array index", mapping: "{{body.items.1.sku}}", want: "B"},
		{name: "missing body path", mapping: "{{body.customer.absent}}", want: ""},
		{name: "body path through scalar", mapping: "{{body.order.value}}", want: ""},
		{name: "mapping inside text", mapping: "id-{{body.order}}-{{subject}}", want: "id-123-orders.created"},
		{name: "unknown mapping", mapping: "{{unknown}}", want: ""},
		{name: "unterminated mapping", mapping: "{{subject", want: "{{subject"},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := resolveMapping(tt.mapping, source); got != tt.want {
				t.Errorf("resolveMapping(%q) = %q, want %q", tt.mapping, got, tt.want)
			}
		})
	}
}

func TestResolveMappingWithInvalidBodyIsEmpty(t *testing.T) {
	source := Source{Body: []byte(`not JSON`)}

	if got := resolveMapping("{{body.order}}", source); got != "" {
		t.Errorf("resolveMapping() = %q, want an empty string", got)
	}
}

func TestResolveConfigMappings(t *testing.T) {
	source := Source{
		Subject: "orders.created",
		Headers: nats.Header{"Tenant": {"acme"}},
		Body:    []byte(`{"order":123,"items":["a","b"]}`),
	}
	work := Config{
		Command:  []string{"run", "{{body.order}}", "tenant-{{header.tenant}}"},
		Args:     []string{"{{subject}}", "{{body.items}}"},
		Out:      []config.Output{{Subject: "review.created", Default: "{{body.order}}"}, {Default: "static"}},
		Attempts: 2,
	}

	resolved := resolveConfig(work, source)

	wantCommand := []string{"run", "123", "tenant-acme"}
	if !reflect.DeepEqual(resolved.Command, wantCommand) {
		t.Errorf("Command = %v, want %v", resolved.Command, wantCommand)
	}
	wantArgs := []string{"orders.created", `["a","b"]`}
	if !reflect.DeepEqual(resolved.Args, wantArgs) {
		t.Errorf("Args = %v, want %v", resolved.Args, wantArgs)
	}
	if got := resolved.Out[0].Default; got != "123" {
		t.Errorf("Out[0].Default = %q, want %q", got, "123")
	}
	if got := resolved.Out[1].Default; got != "static" {
		t.Errorf("Out[1].Default = %q, want %q", got, "static")
	}
	if resolved.Out[0].Subject != "review.created" {
		t.Errorf("Out[0].Subject = %q, want %q", resolved.Out[0].Subject, "review.created")
	}
	if resolved.Attempts != 2 {
		t.Errorf("Attempts = %d, want 2", resolved.Attempts)
	}

	if work.Command[1] != "{{body.order}}" || work.Args[0] != "{{subject}}" || work.Out[0].Default != "{{body.order}}" {
		t.Errorf("resolveConfig() mutated the source config: %+v", work)
	}
}

func TestBuildPlanResolvesConfigMappings(t *testing.T) {
	created := time.Date(2026, 12, 2, 12, 0, 0, 0, time.UTC)
	source := Source{
		Subject: "orders.created",
		Headers: nats.Header{"Tenant": {"acme"}},
		Body:    []byte(`{"order":123}`),
		Created: created,
	}
	args := Args{
		Stream:   "octoba",
		Epoch:    created.Format(time.RFC3339),
		Sequence: 42,
		Subject:  source.Subject,
	}
	work := Config{
		Command: []string{"run", "{{body.order}}"},
		Args:    []string{"{{header.tenant}}"},
		Out:     []config.Output{{Subject: "review.created", Default: "{{subject}}"}},
	}

	plan, err := BuildPlan(args, work, Settings{}, source, "/inputs")
	if err != nil {
		t.Fatalf("BuildPlan() error = %v", err)
	}

	if got := plan.Config.Command[1]; got != "123" {
		t.Errorf("Command[1] = %q, want %q", got, "123")
	}
	if got := plan.Config.Args[0]; got != "acme" {
		t.Errorf("Args[0] = %q, want %q", got, "acme")
	}
	if got := plan.Config.Out[0].Default; got != "orders.created" {
		t.Errorf("Out[0].Default = %q, want %q", got, "orders.created")
	}
}
