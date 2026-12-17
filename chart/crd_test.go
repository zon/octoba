package chart_test

import (
	"reflect"
	"strings"
	"testing"

	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
)

func TestChartRendersOctobaConfigCRD(t *testing.T) {
	resources := render(t, baseValues("shop"))
	crd := find(t, resources, "CustomResourceDefinition", "", "octobaconfigs.octoba.io")

	if got := crd.GetAnnotations()["helm.sh/resource-policy"]; got != "keep" {
		t.Errorf("resource policy = %q, want keep", got)
	}
	if got := nestedString(t, crd, "spec", "group"); got != "octoba.io" {
		t.Errorf("group = %q, want octoba.io", got)
	}
	if got := nestedString(t, crd, "spec", "scope"); got != "Namespaced" {
		t.Errorf("scope = %q, want Namespaced", got)
	}
	for field, want := range map[string]string{
		"kind":     "OctobaConfig",
		"listKind": "OctobaConfigList",
		"plural":   "octobaconfigs",
		"singular": "octobaconfig",
	} {
		if got := nestedString(t, crd, "spec", "names", field); got != want {
			t.Errorf("names.%s = %q, want %q", field, got, want)
		}
	}

	version := chartCRDVersion(t, crd)
	if got, _, _ := unstructured.NestedString(version, "name"); got != "v1alpha1" {
		t.Errorf("version name = %q, want v1alpha1", got)
	}
	if got, _, _ := unstructured.NestedBool(version, "served"); !got {
		t.Error("version is not served")
	}
	if got, _, _ := unstructured.NestedBool(version, "storage"); !got {
		t.Error("version is not the storage version")
	}
	if _, found, _ := unstructured.NestedMap(version, "subresources", "status"); !found {
		t.Error("version has no status subresource")
	}

	if got := chartCRDNestedString(t, version, "schema", "openAPIV3Schema", "properties", "spec", "type"); got != "object" {
		t.Errorf("spec type = %q, want object", got)
	}
	rootRequired := chartCRDNestedStrings(t, version, "schema", "openAPIV3Schema", "required")
	if !contains(rootRequired, "spec") {
		t.Errorf("root required = %v, want it to contain spec", rootRequired)
	}
	required := chartCRDNestedStrings(t, version, "schema", "openAPIV3Schema", "properties", "spec", "required")
	for _, want := range []string{"octobaNamespace"} {
		if !contains(required, want) {
			t.Errorf("spec.required = %v, want it to contain %q", required, want)
		}
	}
	for _, unwanted := range []string{"workflows", "triggers", "schedule"} {
		if contains(required, unwanted) {
			t.Errorf("spec.required = %v, want it not to contain %q", required, unwanted)
		}
	}
}

func TestChartOctobaConfigCRDRequiresWorkflowFields(t *testing.T) {
	resources := render(t, baseValues("shop"))
	version := chartCRDVersion(t, find(t, resources, "CustomResourceDefinition", "", "octobaconfigs.octoba.io"))

	triggerRequired := chartCRDNestedStrings(
		t,
		version,
		"schema", "openAPIV3Schema", "properties", "spec", "properties", "triggers", "items", "required",
	)
	for _, want := range []string{"name", "subjects"} {
		if !contains(triggerRequired, want) {
			t.Errorf("trigger required = %v, want it to contain %q", triggerRequired, want)
		}
	}

	scheduleRequired := chartCRDNestedStrings(
		t,
		version,
		"schema", "openAPIV3Schema", "properties", "spec", "properties", "schedule", "items", "required",
	)
	for _, want := range []string{"name", "cron"} {
		if !contains(scheduleRequired, want) {
			t.Errorf("schedule required = %v, want it to contain %q", scheduleRequired, want)
		}
	}
}

func TestChartOctobaConfigCRDListsGitIdentity(t *testing.T) {
	resources := render(t, baseValues("shop"))
	version := chartCRDVersion(t, find(t, resources, "CustomResourceDefinition", "", "octobaconfigs.octoba.io"))

	git := chartCRDNestedMap(
		t,
		version,
		"schema", "openAPIV3Schema", "properties", "spec", "properties", "git",
	)
	if got, _, _ := unstructured.NestedString(git, "type"); got != "object" {
		t.Errorf("git type = %q, want object", got)
	}
	user := chartCRDNestedMap(t, git, "properties", "user")
	if got, _, _ := unstructured.NestedString(user, "type"); got != "object" {
		t.Errorf("git.user type = %q, want object", got)
	}
	for _, field := range []string{"name", "email"} {
		property := chartCRDNestedMap(t, user, "properties", field)
		if got, _, _ := unstructured.NestedString(property, "type"); got != "string" {
			t.Errorf("git.user.%s type = %q, want string", field, got)
		}
	}
}

func TestChartOctobaConfigCRDListsWebhooks(t *testing.T) {
	resources := render(t, baseValues("shop"))
	version := chartCRDVersion(t, find(t, resources, "CustomResourceDefinition", "", "octobaconfigs.octoba.io"))

	webhooks := chartCRDNestedMap(
		t,
		version,
		"schema", "openAPIV3Schema", "properties", "spec", "properties", "webhooks",
	)
	if got, _, _ := unstructured.NestedString(webhooks, "type"); got != "array" {
		t.Errorf("webhooks type = %q, want array", got)
	}
	item := chartCRDNestedMap(t, webhooks, "items")
	if got, _, _ := unstructured.NestedString(item, "type"); got != "object" {
		t.Errorf("webhooks.items.type = %q, want object", got)
	}
	required := chartCRDNestedStrings(t, item, "required")
	if !contains(required, "subject") {
		t.Errorf("webhooks.items.required = %v, want it to contain subject", required)
	}
	properties := chartCRDNestedMap(t, item, "properties")
	if got, _, _ := unstructured.NestedString(properties, "subject", "type"); got != "string" {
		t.Errorf("webhooks subject type = %q, want string", got)
	}
	events := chartCRDNestedMap(t, properties, "events")
	if got, _, _ := unstructured.NestedString(events, "type"); got != "array" {
		t.Errorf("webhooks events type = %q, want array", got)
	}
	if got, _, _ := unstructured.NestedString(events, "items", "type"); got != "string" {
		t.Errorf("webhooks events item type = %q, want string", got)
	}
	filters := chartCRDNestedMap(t, properties, "filters")
	if got, _, _ := unstructured.NestedString(filters, "type"); got != "object" {
		t.Errorf("webhooks filters type = %q, want object", got)
	}
	for _, list := range []string{"require", "reject"} {
		entries := chartCRDNestedMap(t, filters, "properties", list)
		if got, _, _ := unstructured.NestedString(entries, "type"); got != "array" {
			t.Errorf("webhooks filters.%s type = %q, want array", list, got)
		}
		entry := chartCRDNestedMap(t, entries, "items")
		entryRequired := chartCRDNestedStrings(t, entry, "required")
		for _, want := range []string{"path", "values"} {
			if !contains(entryRequired, want) {
				t.Errorf("webhooks filters.%s.items.required = %v, want it to contain %q", list, entryRequired, want)
			}
		}
		entryProperties := chartCRDNestedMap(t, entry, "properties")
		if got, _, _ := unstructured.NestedString(entryProperties, "path", "type"); got != "string" {
			t.Errorf("webhooks filters.%s path type = %q, want string", list, got)
		}
		values := chartCRDNestedMap(t, entryProperties, "values")
		if got, _, _ := unstructured.NestedString(values, "type"); got != "array" {
			t.Errorf("webhooks filters.%s values type = %q, want array", list, got)
		}
		if got, _, _ := unstructured.NestedString(values, "items", "type"); got != "string" {
			t.Errorf("webhooks filters.%s values item type = %q, want string", list, got)
		}
	}
}

func TestChartOctobaConfigCRDListsTriggersAndSchedule(t *testing.T) {
	resources := render(t, baseValues("shop"))
	version := chartCRDVersion(t, find(t, resources, "CustomResourceDefinition", "", "octobaconfigs.octoba.io"))

	specProperties, found, err := unstructured.NestedMap(
		version,
		"schema", "openAPIV3Schema", "properties", "spec", "properties",
	)
	if err != nil || !found {
		t.Fatalf("spec properties: found=%t err=%v", found, err)
	}
	if _, ok := specProperties["workflows"]; ok {
		t.Error("spec still has a workflows property")
	}
	if _, ok := specProperties["publishImage"]; !ok {
		t.Error("spec has no publishImage property")
	}
	for _, list := range []string{"triggers", "schedule"} {
		entry, ok := specProperties[list].(map[string]any)
		if !ok {
			t.Errorf("spec.%s = %T, want an object", list, specProperties[list])
			continue
		}
		if got, _, _ := unstructured.NestedString(entry, "type"); got != "array" {
			t.Errorf("spec.%s.type = %q, want array", list, got)
		}

		itemProperties, found, err := unstructured.NestedMap(entry, "items", "properties")
		if err != nil || !found {
			t.Errorf("spec.%s.items.properties: found=%t err=%v", list, found, err)
			continue
		}
		for _, field := range []string{
			"name", "prompt", "command", "args", "image", "model",
			"deadLetter", "ttl", "mutex", "out", "secrets",
		} {
			if _, ok := itemProperties[field]; !ok {
				t.Errorf("spec.%s.items.properties has no %s", list, field)
			}
		}
	}
}

func TestChartOctobaConfigCRDUsesObjectForms(t *testing.T) {
	resources := render(t, baseValues("shop"))
	version := chartCRDVersion(t, find(t, resources, "CustomResourceDefinition", "", "octobaconfigs.octoba.io"))

	for _, path := range [][]string{
		{"image"},
		{"publishImage"},
		{"deadLetter"},
		{"secrets", "items"},
		{"repos", "items"},
		{"triggers", "items", "properties", "image"},
		{"triggers", "items", "properties", "deadLetter"},
		{"triggers", "items", "properties", "out", "items"},
		{"triggers", "items", "properties", "secrets", "items"},
		{"schedule", "items", "properties", "image"},
		{"schedule", "items", "properties", "deadLetter"},
		{"schedule", "items", "properties", "out", "items"},
		{"schedule", "items", "properties", "secrets", "items"},
	} {
		fields := append([]string{"schema", "openAPIV3Schema", "properties", "spec", "properties"}, append(path, "type")...)
		if got := chartCRDNestedString(t, version, fields...); got != "object" {
			t.Errorf("%s type = %q, want object", strings.Join(path, "."), got)
		}
	}
}

func TestChartOctobaConfigCRDAcceptsSchemasAndReferences(t *testing.T) {
	resources := render(t, baseValues("shop"))
	version := chartCRDVersion(t, find(t, resources, "CustomResourceDefinition", "", "octobaconfigs.octoba.io"))

	schemas := chartCRDNestedMap(
		t,
		version,
		"schema", "openAPIV3Schema", "properties", "spec", "properties", "schemas",
	)
	if got, _, _ := unstructured.NestedString(schemas, "type"); got != "object" {
		t.Errorf("schemas type = %q, want object", got)
	}
	entry := chartCRDNestedMap(t, schemas, "additionalProperties")
	if got, _, _ := unstructured.NestedString(entry, "type"); got != "object" {
		t.Errorf("schema entry type = %q, want object", got)
	}
	if got, _, _ := unstructured.NestedBool(entry, "x-kubernetes-preserve-unknown-fields"); !got {
		t.Error("schema entry does not preserve unknown fields")
	}

	triggerInput := chartCRDNestedMap(
		t,
		version,
		"schema", "openAPIV3Schema", "properties", "spec", "properties", "triggers", "items", "properties", "input",
	)
	if got, _, _ := unstructured.NestedString(triggerInput, "type"); got != "object" {
		t.Errorf("trigger input type = %q, want object", got)
	}
	inputSchema := chartCRDNestedMap(t, triggerInput, "properties", "schema")
	if got, _, _ := unstructured.NestedString(inputSchema, "type"); got != "string" {
		t.Errorf("trigger input schema type = %q, want string", got)
	}

	scheduleProperties := chartCRDNestedMap(
		t,
		version,
		"schema", "openAPIV3Schema", "properties", "spec", "properties", "schedule", "items", "properties",
	)
	if _, ok := scheduleProperties["input"]; ok {
		t.Error("schedule properties include input")
	}

	for _, list := range []string{"triggers", "schedule"} {
		output := chartCRDNestedMap(
			t,
			version,
			"schema", "openAPIV3Schema", "properties", "spec", "properties", list, "items", "properties", "out", "items",
		)
		outputSchema := chartCRDNestedMap(t, output, "properties", "schema")
		if got, _, _ := unstructured.NestedString(outputSchema, "type"); got != "string" {
			t.Errorf("%s output schema type = %q, want string", list, got)
		}
	}
}

func TestChartOctobaConfigCRDWorkflowFields(t *testing.T) {
	resources := render(t, baseValues("shop"))
	version := chartCRDVersion(t, find(t, resources, "CustomResourceDefinition", "", "octobaconfigs.octoba.io"))

	triggerProperties := chartCRDNestedMap(
		t,
		version,
		"schema", "openAPIV3Schema", "properties", "spec", "properties", "triggers", "items", "properties",
	)
	scheduleProperties := chartCRDNestedMap(
		t,
		version,
		"schema", "openAPIV3Schema", "properties", "spec", "properties", "schedule", "items", "properties",
	)

	for _, field := range []string{"subjects", "input"} {
		if _, ok := triggerProperties[field]; !ok {
			t.Errorf("trigger properties have no %s", field)
		}
		if _, ok := scheduleProperties[field]; ok {
			t.Errorf("schedule properties include %s", field)
		}
	}
	if _, ok := triggerProperties["cron"]; ok {
		t.Error("trigger properties include cron")
	}
	if _, ok := scheduleProperties["cron"]; !ok {
		t.Error("schedule properties have no cron")
	}

	for list, want := range map[string]int64{"triggers": 63, "schedule": 52} {
		properties := triggerProperties
		if list == "schedule" {
			properties = scheduleProperties
		}
		name := chartCRDNestedMap(t, properties, "name")
		got, found, err := unstructured.NestedInt64(name, "maxLength")
		if err != nil || !found {
			t.Errorf("%s name maxLength: found=%t err=%v", list, found, err)
			continue
		}
		if got != want {
			t.Errorf("%s name maxLength = %d, want %d", list, got, want)
		}
	}

	delete(triggerProperties, "name")
	delete(triggerProperties, "subjects")
	delete(triggerProperties, "input")
	delete(scheduleProperties, "name")
	delete(scheduleProperties, "cron")
	if !reflect.DeepEqual(triggerProperties, scheduleProperties) {
		t.Errorf("shared workflow properties differ:\ntriggers = %#v\nschedule = %#v", triggerProperties, scheduleProperties)
	}
}

func chartCRDVersion(t *testing.T, crd *unstructured.Unstructured) map[string]any {
	t.Helper()

	versions, found, err := unstructured.NestedSlice(crd.Object, "spec", "versions")
	if err != nil || !found || len(versions) != 1 {
		t.Fatalf("versions = %v (found=%t err=%v), want one", versions, found, err)
	}
	version, ok := versions[0].(map[string]any)
	if !ok {
		t.Fatalf("version = %T, want an object", versions[0])
	}
	return version
}

func chartCRDNestedString(t *testing.T, object map[string]any, fields ...string) string {
	t.Helper()
	value, found, err := unstructured.NestedString(object, fields...)
	if err != nil || !found {
		t.Fatalf("nested string %v: found=%t err=%v", fields, found, err)
	}
	return value
}

func chartCRDNestedStrings(t *testing.T, object map[string]any, fields ...string) []string {
	t.Helper()
	values, found, err := unstructured.NestedStringSlice(object, fields...)
	if err != nil || !found {
		t.Fatalf("nested strings %v: found=%t err=%v", fields, found, err)
	}
	return values
}

func chartCRDNestedMap(t *testing.T, object map[string]any, fields ...string) map[string]any {
	t.Helper()
	value, found, err := unstructured.NestedMap(object, fields...)
	if err != nil || !found {
		t.Fatalf("nested map %v: found=%t err=%v", fields, found, err)
	}
	return value
}
