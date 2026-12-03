package cli

import (
	"bytes"
	"strings"
	"testing"

	"github.com/zon/octoba/internal/bootstrap"
)

func TestDispatcherMissingSettingExitsNonZero(t *testing.T) {
	t.Setenv(bootstrap.EnvNATSURL, "")

	var stdout, stderr bytes.Buffer
	code := Run([]string{"dispatcher"}, &stdout, &stderr)

	if code == 0 {
		t.Fatalf("Run() = 0, want non-zero")
	}
	if !strings.Contains(stderr.String(), bootstrap.EnvNATSURL) {
		t.Errorf("error does not name %q:\n%s", bootstrap.EnvNATSURL, stderr.String())
	}
}
