package config

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"go.yaml.in/yaml/v3"
)

// DefaultOctobaNamespace is used when a config file does not set octobaNamespace.
const DefaultOctobaNamespace = "octoba"

const maxConfigNameLength = 63

// Config is one parsed .octoba/*.yaml file.
type Config struct {
	File            string `yaml:"-"`
	Name            string `yaml:"-"`
	Namespace       string `yaml:"namespace"`
	OctobaNamespace string `yaml:"octobaNamespace"`
}

// Set holds every config file found under .octoba.
type Set struct {
	Configs         []*Config
	OctobaNamespace string
}

// Error reports the config file and field that failed validation.
type Error struct {
	File    string
	Field   string
	Message string
}

func (e *Error) Error() string {
	if e.Field == "" {
		return fmt.Sprintf("%s: %s", e.File, e.Message)
	}
	return fmt.Sprintf("%s: %s: %s", e.File, e.Field, e.Message)
}

// Load reads and validates every .octoba/*.yaml file under root.
func Load(root string) (*Set, error) {
	dir := filepath.Join(root, ".octoba")
	entries, err := os.ReadDir(dir)
	if err != nil {
		return nil, fmt.Errorf("read config files: %w", err)
	}

	set := &Set{}
	firstFile := ""
	for _, entry := range entries {
		if entry.IsDir() || filepath.Ext(entry.Name()) != ".yaml" {
			continue
		}

		config, err := loadFile(dir, entry.Name())
		if err != nil {
			return nil, err
		}

		if len(set.Configs) == 0 {
			set.OctobaNamespace = config.OctobaNamespace
			firstFile = config.File
		} else if config.OctobaNamespace != set.OctobaNamespace {
			return nil, &Error{
				File:  config.File,
				Field: "octobaNamespace",
				Message: fmt.Sprintf(
					"%q conflicts with %q from %s",
					config.OctobaNamespace,
					set.OctobaNamespace,
					firstFile,
				),
			}
		}

		set.Configs = append(set.Configs, config)
	}

	return set, nil
}

func loadFile(dir, fileName string) (*Config, error) {
	file := filepath.Join(".octoba", fileName)
	name := strings.TrimSuffix(fileName, ".yaml")
	if len(name) > maxConfigNameLength {
		return nil, &Error{
			File:    file,
			Field:   "name",
			Message: fmt.Sprintf("config name %q is longer than %d characters", name, maxConfigNameLength),
		}
	}

	data, err := os.ReadFile(filepath.Join(dir, fileName))
	if err != nil {
		return nil, &Error{File: file, Message: err.Error()}
	}

	var config Config
	if err := yaml.Unmarshal(data, &config); err != nil {
		return nil, &Error{File: file, Message: fmt.Sprintf("parse config: %v", err)}
	}

	config.File = file
	config.Name = name
	if config.Namespace == "" {
		return nil, &Error{File: file, Field: "namespace", Message: "required"}
	}
	if config.OctobaNamespace == "" {
		config.OctobaNamespace = DefaultOctobaNamespace
	}

	return &config, nil
}
