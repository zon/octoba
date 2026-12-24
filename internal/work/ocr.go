package work

import (
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
)

const (
	// OpenCodeConfigPath is where the work step reads the OpenCode config.
	OpenCodeConfigPath = "/etc/opencode/opencode.json"
	// OCRHomeEnv overrides the directory holding the OCR config.
	OCRHomeEnv = "OCR_HOME"
)

type openCodeConfig struct {
	Providers map[string]openCodeProvider `json:"providers"`
}

type openCodeProvider struct {
	Settings openCodeSettings `json:"settings"`
}

type openCodeSettings struct {
	APIKey string `json:"apiKey"`
}

type ocrConfig struct {
	Provider  string                 `json:"provider"`
	Model     string                 `json:"model"`
	Providers map[string]ocrProvider `json:"providers"`
}

type ocrProvider struct {
	APIKey string `json:"api_key"`
}

type directoryCreator interface {
	MkdirAll(name string, perm fs.FileMode) error
}

func setupOCRConfig(config Config, openCodePath, ocrHome string, getenv func(string) string, filesystem Filesystem) error {
	if config.Model == "" {
		return nil
	}
	if openCodePath == "" {
		openCodePath = OpenCodeConfigPath
	}
	if filesystem == nil {
		filesystem = OSFilesystem{}
	}
	if getenv == nil {
		getenv = os.Getenv
	}

	provider, model, err := parseOCRModel(config.Model)
	if err != nil {
		return err
	}

	data, err := filesystem.ReadFile(openCodePath)
	if errors.Is(err, fs.ErrNotExist) {
		return nil
	}
	if err != nil {
		return fmt.Errorf("read OpenCode config %q for OCR: %w", openCodePath, err)
	}

	var openCode openCodeConfig
	if err := json.Unmarshal(data, &openCode); err != nil {
		return fmt.Errorf("parse OpenCode config %q for OCR: %w", openCodePath, err)
	}
	providers := make(map[string]ocrProvider, len(openCode.Providers))
	for name, entry := range openCode.Providers {
		if entry.Settings.APIKey != "" {
			providers[name] = ocrProvider{APIKey: entry.Settings.APIKey}
		}
	}
	if providers[provider].APIKey == "" {
		return fmt.Errorf("OpenCode config %q has no API key for provider %q", openCodePath, provider)
	}

	rendered, err := json.Marshal(ocrConfig{
		Provider:  provider,
		Model:     model,
		Providers: providers,
	})
	if err != nil {
		return fmt.Errorf("render OCR config: %w", err)
	}

	dir, err := resolveOCRHome(ocrHome, getenv)
	if err != nil {
		return err
	}
	if creator, ok := filesystem.(directoryCreator); ok {
		if err := creator.MkdirAll(dir, 0o700); err != nil {
			return fmt.Errorf("create OCR config directory %q: %w", dir, err)
		}
	}
	path := filepath.Join(dir, "config.json")
	if err := filesystem.WriteFile(path, rendered, 0o600); err != nil {
		return fmt.Errorf("write OCR config %q: %w", path, err)
	}
	return nil
}

func parseOCRModel(effective string) (string, string, error) {
	provider, name, ok := strings.Cut(effective, "/")
	if !ok || provider == "" || name == "" {
		return "", "", fmt.Errorf("OCR model %q must use <provider>/<model>", effective)
	}
	model, _, _ := strings.Cut(name, "#")
	if model == "" {
		return "", "", fmt.Errorf("OCR model %q has an empty model name", effective)
	}
	return provider, model, nil
}

func resolveOCRHome(ocrHome string, getenv func(string) string) (string, error) {
	if ocrHome == "" {
		ocrHome = strings.TrimSpace(getenv(OCRHomeEnv))
	}
	if ocrHome != "" {
		return ocrHome, nil
	}
	if home := strings.TrimSpace(getenv("HOME")); home != "" {
		return filepath.Join(home, ".opencodereview"), nil
	}
	home, err := os.UserHomeDir()
	if err != nil {
		return "", fmt.Errorf("resolve OCR home: %w", err)
	}
	return filepath.Join(home, ".opencodereview"), nil
}
