package work

import (
	"encoding/json"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestSetupOCRConfigWritesCredentialsFromOpenCodeConfig(t *testing.T) {
	openCodePath := filepath.Join(t.TempDir(), "opencode.json")
	writeOpenCodeConfig(t, openCodePath, map[string]string{
		"deepseek":  "deepseek-key",
		"anthropic": "anthropic-key",
	})
	ocrHome := filepath.Join(t.TempDir(), "ocr")

	err := setupOCRConfig(Config{Model: "deepseek/deepseek-flash#high"}, openCodePath, ocrHome, nil, OSFilesystem{})
	if err != nil {
		t.Fatalf("setupOCRConfig() error = %v", err)
	}

	path := filepath.Join(ocrHome, "config.json")
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("read OCR config: %v", err)
	}
	var config struct {
		Provider  string `json:"provider"`
		Model     string `json:"model"`
		Providers map[string]struct {
			APIKey string `json:"api_key"`
		} `json:"providers"`
	}
	if err := json.Unmarshal(data, &config); err != nil {
		t.Fatalf("parse OCR config: %v\n%s", err, data)
	}
	if config.Provider != "deepseek" {
		t.Errorf("provider = %q, want deepseek", config.Provider)
	}
	if config.Model != "deepseek-flash" {
		t.Errorf("model = %q, want deepseek-flash", config.Model)
	}
	if got := config.Providers["deepseek"].APIKey; got != "deepseek-key" {
		t.Errorf("deepseek api_key = %q, want deepseek-key", got)
	}
	if got := config.Providers["anthropic"].APIKey; got != "anthropic-key" {
		t.Errorf("anthropic api_key = %q, want anthropic-key", got)
	}
	info, err := os.Stat(path)
	if err != nil {
		t.Fatalf("stat OCR config: %v", err)
	}
	if got := info.Mode().Perm(); got != 0o600 {
		t.Errorf("OCR config mode = %o, want 600", got)
	}
}

func TestSetupOCRConfigSkipsWithoutModel(t *testing.T) {
	files := newOCRTestFilesystem()
	err := setupOCRConfig(Config{}, "/missing/opencode.json", "/tmp/ocr", nil, files)
	if err != nil {
		t.Fatalf("setupOCRConfig() error = %v", err)
	}
	if files.writes != 0 {
		t.Errorf("writes = %d, want none", files.writes)
	}
}

func TestSetupOCRConfigSkipsMissingOpenCodeConfig(t *testing.T) {
	files := newOCRTestFilesystem()
	err := setupOCRConfig(Config{Model: "deepseek/deepseek-flash"}, "/missing/opencode.json", "/tmp/ocr", nil, files)
	if err != nil {
		t.Fatalf("setupOCRConfig() error = %v", err)
	}
	if files.writes != 0 {
		t.Errorf("writes = %d, want none", files.writes)
	}
}

func TestSetupOCRConfigUsesOCRHomeEnvironment(t *testing.T) {
	openCodePath := "/etc/opencode/opencode.json"
	files := newOCRTestFilesystem()
	files.files[openCodePath] = []byte(`{"providers":{"anthropic":{"settings":{"apiKey":"key"}}}}`)
	home := "/tmp/ocr-home"

	err := setupOCRConfig(
		Config{Model: "anthropic/claude-sonnet-5"},
		openCodePath,
		"",
		func(name string) string {
			if name == OCRHomeEnv {
				return home
			}
			return ""
		},
		files,
	)
	if err != nil {
		t.Fatalf("setupOCRConfig() error = %v", err)
	}
	if _, ok := files.file(filepath.Join(home, "config.json")); !ok {
		t.Errorf("files = %v, want OCR config under OCR_HOME", files.paths())
	}
}

func TestSetupOCRConfigUsesHomeDirectory(t *testing.T) {
	openCodePath := "/etc/opencode/opencode.json"
	files := newOCRTestFilesystem()
	files.files[openCodePath] = []byte(`{"providers":{"anthropic":{"settings":{"apiKey":"key"}}}}`)
	home := "/home/work"

	err := setupOCRConfig(
		Config{Model: "anthropic/claude-sonnet-5"},
		openCodePath,
		"",
		func(name string) string {
			if name == "HOME" {
				return home
			}
			return ""
		},
		files,
	)
	if err != nil {
		t.Fatalf("setupOCRConfig() error = %v", err)
	}
	if _, ok := files.file(filepath.Join(home, ".opencodereview", "config.json")); !ok {
		t.Errorf("files = %v, want OCR config under HOME", files.paths())
	}
}

func TestSetupOCRConfigErrors(t *testing.T) {
	tests := []struct {
		name     string
		model    string
		content  string
		want     string
		writeErr error
	}{
		{
			name:  "invalid model",
			model: "deepseek",
			want:  "must use <provider>/<model>",
		},
		{
			name:    "invalid OpenCode JSON",
			model:   "deepseek/deepseek-flash",
			content: "[",
			want:    "parse OpenCode config",
		},
		{
			name:    "missing provider key",
			model:   "openai/gpt-5",
			content: `{"providers":{"deepseek":{"settings":{"apiKey":"key"}}}}`,
			want:    `no API key for provider "openai"`,
		},
		{
			name:     "write failure",
			model:    "deepseek/deepseek-flash",
			content:  `{"providers":{"deepseek":{"settings":{"apiKey":"key"}}}}`,
			want:     "write OCR config",
			writeErr: errors.New("disk full"),
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			path := "/etc/opencode/opencode.json"
			files := newOCRTestFilesystem()
			if tt.content != "" {
				files.files[path] = []byte(tt.content)
			} else {
				files.files[path] = []byte(`{"providers":{"deepseek":{"settings":{"apiKey":"key"}}}}`)
			}
			files.err = tt.writeErr

			err := setupOCRConfig(Config{Model: tt.model}, path, "/tmp/ocr", nil, files)
			if err == nil || !strings.Contains(err.Error(), tt.want) {
				t.Fatalf("setupOCRConfig() error = %v, want it to contain %q", err, tt.want)
			}
		})
	}
}

func writeOpenCodeConfig(t *testing.T, path string, keys map[string]string) {
	t.Helper()

	type provider struct {
		Settings struct {
			APIKey string `json:"apiKey"`
		} `json:"settings"`
	}
	providers := make(map[string]provider, len(keys))
	for name, key := range keys {
		var entry provider
		entry.Settings.APIKey = key
		providers[name] = entry
	}
	data, err := json.Marshal(map[string]any{"providers": providers})
	if err != nil {
		t.Fatalf("marshal OpenCode config: %v", err)
	}
	if err := os.WriteFile(path, data, 0o644); err != nil {
		t.Fatalf("write OpenCode config: %v", err)
	}
}

type ocrTestFilesystem struct {
	files  map[string][]byte
	writes int
	err    error
}

func newOCRTestFilesystem() *ocrTestFilesystem {
	return &ocrTestFilesystem{files: make(map[string][]byte)}
}

func (f *ocrTestFilesystem) ReadFile(name string) ([]byte, error) {
	data, ok := f.files[name]
	if !ok {
		return nil, fs.ErrNotExist
	}
	return data, nil
}

func (f *ocrTestFilesystem) WriteFile(name string, data []byte, _ fs.FileMode) error {
	if f.err != nil {
		return f.err
	}
	f.files[name] = append([]byte(nil), data...)
	f.writes++
	return nil
}

func (f *ocrTestFilesystem) file(name string) ([]byte, bool) {
	data, ok := f.files[name]
	return data, ok
}

func (f *ocrTestFilesystem) paths() []string {
	paths := make([]string, 0, len(f.files))
	for path := range f.files {
		paths = append(paths, path)
	}
	return paths
}
