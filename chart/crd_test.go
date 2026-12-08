package chart_test

import (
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
	for _, want := range []string{"octobaNamespace", "workflows"} {
		if !contains(required, want) {
			t.Errorf("spec.required = %v, want it to contain %q", required, want)
		}
	}
}

func TestChartOctobaConfigCRDRequiresFields(t *testing.T) {
	resources := render(t, baseValues("shop"))
	version := chartCRDVersion(t, find(t, resources, "CustomResourceDefinition", "", "octobaconfigs.octoba.io"))

	required := chartCRDNestedStrings(t, version, "schema", "openAPIV3Schema", "properties", "spec", "required")
	if !contains(required, "workflows") {
		t.Errorf("spec.required = %v, want it to contain workflows", required)
	}

	workflowRequired := chartCRDNestedStrings(
		t,
		version,
		"schema", "openAPIV3Schema", "properties", "spec", "properties", "workflows", "items", "required",
	)
	for _, want := range []string{"name", "subjects"} {
		if !contains(workflowRequired, want) {
			t.Errorf("workflow required = %v, want it to contain %q", workflowRequired, want)
		}
	}
}

func TestChartOctobaConfigCRDUsesObjectForms(t *testing.T) {
	resources := render(t, baseValues("shop"))
	version := chartCRDVersion(t, find(t, resources, "CustomResourceDefinition", "", "octobaconfigs.octoba.io"))

	for _, path := range [][]string{
		{"image"},
		{"deadLetter"},
		{"secrets", "items"},
		{"repos", "items"},
		{"workflows", "items", "properties", "image"},
		{"workflows", "items", "properties", "deadLetter"},
		{"workflows", "items", "properties", "out", "items"},
		{"workflows", "items", "properties", "secrets", "items"},
	} {
		fields := append([]string{"schema", "openAPIV3Schema", "properties", "spec", "properties"}, append(path, "type")...)
		if got := chartCRDNestedString(t, version, fields...); got != "object" {
			t.Errorf("%s type = %q, want object", strings.Join(path, "."), got)
		}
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
