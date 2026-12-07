//go:build e2e

package e2e

import "testing"

func TestKindSuiteUsesConfiguredChartPackage(t *testing.T) {
	t.Run("uses the local chart by default", func(t *testing.T) {
		t.Setenv(chartPathEnvironment, "")

		if got := resolveChartPath("/repo"); got != "/repo/chart" {
			t.Errorf("chart path = %q, want /repo/chart", got)
		}
	})

	t.Run("uses the packaged chart from the environment", func(t *testing.T) {
		t.Setenv(chartPathEnvironment, " /tmp/octoba-1.2.3.tgz ")

		if got := resolveChartPath("/repo"); got != "/tmp/octoba-1.2.3.tgz" {
			t.Errorf("chart path = %q, want /tmp/octoba-1.2.3.tgz", got)
		}
	})
}
