package webhooks

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
)

// LoadSnapshot reads the webhooks config and the secret for each configured repo.
// Secrets live under dir/<secret>/secret.
func LoadSnapshot(configPath, secretDir string) (*Snapshot, error) {
	config, err := Load(configPath)
	if err != nil {
		return nil, err
	}

	secrets, err := loadSecrets(config, secretDir)
	if err != nil {
		return nil, err
	}
	return &Snapshot{Config: config, Secrets: secrets}, nil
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
