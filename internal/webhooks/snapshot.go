package webhooks

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
)

// LoadSnapshot reads the webhooks config, routes, and the secret for each
// configured repo. Secrets live under dir/<secret>/secret. Routes live next to
// the webhooks config.
func LoadSnapshot(configPath, secretDir string) (*Snapshot, error) {
	config, err := Load(configPath)
	if err != nil {
		return nil, err
	}

	routes, err := loadRoutes(filepath.Join(filepath.Dir(configPath), RoutesFilename))
	if err != nil {
		return nil, err
	}

	secrets, err := loadSecrets(config, secretDir)
	if err != nil {
		return nil, err
	}
	return &Snapshot{Config: config, Routes: routes, Secrets: secrets}, nil
}

func loadRoutes(path string) ([]Route, error) {
	data, err := os.ReadFile(path)
	if errors.Is(err, fs.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, fmt.Errorf("read webhook routes %q: %w", path, err)
	}
	routes, err := ParseRoutes(data)
	if err != nil {
		return nil, fmt.Errorf("parse webhook routes %q: %w", path, err)
	}
	return routes, nil
}

func loadSecrets(config *Config, dir string) (map[string]string, error) {
	secrets := make(map[string]string, len(config.Repos))
	for _, repo := range config.Repos {
		if _, ok := secrets[repo.Secret]; ok {
			continue
		}

		path := filepath.Join(dir, repo.Secret, "secret")
		data, err := os.ReadFile(path)
		if err != nil {
			return nil, fmt.Errorf("read repo secret %q: %w", repo.Secret, err)
		}
		if strings.TrimSpace(string(data)) == "" {
			return nil, fmt.Errorf("repo secret %q is empty", repo.Secret)
		}
		secrets[repo.Secret] = string(data)
	}
	return secrets, nil
}
