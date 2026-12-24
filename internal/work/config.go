package work

import (
	"fmt"
	"os"

	"github.com/zon/octoba/internal/config"
	"go.yaml.in/yaml/v4"
)

const (
	// ConfigPath is where the work ConfigMap is mounted.
	ConfigPath = "/etc/octoba/work.yaml"
	// CredentialDir is where the work step reads its NATS credentials.
	CredentialDir = "/etc/octoba/nats"
	// InputDir is where the work step writes its input files.
	InputDir = "/inputs"

	bodyFileName    = "body.json"
	headersFileName = "headers.json"
)

// Config is the data a work step reads from its ConfigMap.
type Config struct {
	Command    []string                  `yaml:"command"`
	Args       []string                  `yaml:"args,omitempty"`
	Repos      []config.Repo             `yaml:"repos,omitempty"`
	Git        *config.Git               `yaml:"git,omitempty"`
	Input      *config.Input             `yaml:"input,omitempty"`
	Schemas    map[string]map[string]any `yaml:"schemas,omitempty"`
	Out        []config.Output           `yaml:"out,omitempty"`
	DeadLetter *config.DeadLetter        `yaml:"deadLetter,omitempty"`
	Model      string                    `yaml:"model,omitempty"`
	Attempts   int                       `yaml:"attempts"`
	Cron       string                    `yaml:"cron,omitempty"`
}

// FindOutput returns the configured output that publishes to subject.
func (c Config) FindOutput(subject string) (config.Output, bool) {
	for _, output := range c.Out {
		if output.Subject == subject {
			return output, true
		}
	}
	return config.Output{}, false
}

// LoadConfig reads and parses the work ConfigMap.
func LoadConfig(path string) (Config, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return Config{}, fmt.Errorf("read work ConfigMap %q: %w", path, err)
	}

	var work Config
	if err := yaml.Unmarshal(data, &work); err != nil {
		return Config{}, fmt.Errorf("parse work ConfigMap %q: %w", path, err)
	}
	identity, err := resolveGitIdentity(work.Git)
	if err != nil {
		return Config{}, fmt.Errorf("parse work ConfigMap %q: %w", path, err)
	}
	work.Git = &config.Git{User: identity}
	return work, nil
}

func resolveGitIdentity(git *config.Git) (config.GitUser, error) {
	var user config.GitUser
	if git != nil {
		user = git.User
	}
	if err := user.Resolve("git.user"); err != nil {
		return config.GitUser{}, err
	}
	return user, nil
}
