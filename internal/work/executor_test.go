package work

import (
	"os"
	"path/filepath"
	"testing"
)

func TestExecutableDirectory(t *testing.T) {
	if got := executableDirectory("/usr/local/bin/octoba"); got != "/usr/local/bin" {
		t.Errorf("executableDirectory() = %q, want /usr/local/bin", got)
	}

	path, err := os.Executable()
	if err != nil {
		t.Fatalf("os.Executable() error = %v", err)
	}
	if got := executableDirectory(""); got != filepath.Dir(path) {
		t.Errorf("executableDirectory() = %q, want the running binary directory %q", got, filepath.Dir(path))
	}
}
