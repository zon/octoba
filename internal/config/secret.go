package config

import (
	"fmt"
	"path"
	"strings"

	"go.yaml.in/yaml/v4"
)

const (
	defaultSecretDir  = "/etc/octoba/secrets"
	defaultSecretRoot = "/workspace"
)

var builtinSecretDestinations = map[string]struct{}{
	"/etc/octoba/work.yaml": {},
	"/etc/octoba/nats":      {},
	"/etc/octoba/git":       {},
	"/inputs":               {},
	"/outputs":              {},
	"/workspace":            {},
}

// Secret is one Kubernetes Secret mount for a workflow.
type Secret struct {
	Name     string `yaml:"name" json:"name"`
	DestFile string `yaml:"destFile" json:"destFile,omitempty"`
	DestDir  string `yaml:"destDir" json:"destDir,omitempty"`
}

// UnmarshalYAML accepts a Secret name string or a Secret object.
func (s *Secret) UnmarshalYAML(value *yaml.Node) error {
	switch value.Kind {
	case yaml.ScalarNode:
		var name string
		if err := value.Decode(&name); err != nil {
			return err
		}
		s.Name = name
		return nil
	case yaml.MappingNode:
		type secret Secret
		var parsed secret
		if err := value.Decode(&parsed); err != nil {
			return err
		}
		*s = Secret(parsed)
		return nil
	default:
		return fmt.Errorf("secret must be a name string or an object")
	}
}

// Destination returns the resolved mount path.
func (s Secret) Destination() string {
	if s.DestFile != "" {
		return s.DestFile
	}
	return s.DestDir
}

// FileKey returns the Secret key a destFile mount exposes.
func (s Secret) FileKey() string {
	if s.DestFile == "" {
		return ""
	}
	return path.Base(s.DestFile)
}

func (c *Config) resolveSecrets() error {
	secrets, err := c.resolveSecretList(c.Secrets, "secrets")
	if err != nil {
		return err
	}
	c.Secrets = secrets

	for _, pattern := range triggerPatterns(c.Triggers) {
		workflow := c.Triggers[pattern]
		if workflow == nil {
			continue
		}

		if err := c.resolveWorkflowSecrets(workflow, fmt.Sprintf("triggers.%s", pattern)); err != nil {
			return err
		}
	}

	for _, expression := range scheduleExpressions(c.Schedule) {
		workflow := c.Schedule[expression]
		if workflow == nil {
			continue
		}

		if err := c.resolveWorkflowSecrets(workflow, fmt.Sprintf("schedule.%s", expression)); err != nil {
			return err
		}
	}

	return nil
}

func (c *Config) resolveWorkflowSecrets(workflow *Workflow, prefix string) error {
	own, err := c.resolveSecretList(workflow.Secrets, prefix+".secrets")
	if err != nil {
		return err
	}

	effective, fields := mergeSecretLists(c.Secrets, own, prefix)
	if err := c.validateDuplicateSecretDestinations(effective, fields); err != nil {
		return err
	}
	workflow.Secrets = effective
	return nil
}

func (c *Config) resolveSecretList(secrets []Secret, prefix string) ([]Secret, error) {
	if len(secrets) == 0 {
		return nil, nil
	}

	resolved := make([]Secret, len(secrets))
	names := make(map[string]int, len(secrets))

	for index, secret := range secrets {
		field := fmt.Sprintf("%s[%d]", prefix, index)

		if secret.Name == "" {
			return nil, &Error{File: c.File, Field: field, Message: "name is required"}
		}
		if previous, ok := names[secret.Name]; ok {
			return nil, &Error{
				File:  c.File,
				Field: field,
				Message: fmt.Sprintf(
					"secret %q is already mounted by %s[%d]",
					secret.Name,
					prefix,
					previous,
				),
			}
		}
		names[secret.Name] = index

		if secret.DestFile != "" && secret.DestDir != "" {
			return nil, &Error{
				File:    c.File,
				Field:   field,
				Message: "destFile and destDir cannot both be set",
			}
		}

		if err := resolveSecretDestination(&secret); err != nil {
			return nil, &Error{File: c.File, Field: field, Message: err.Error()}
		}
		if err := c.validateSecretDestination(secret, field); err != nil {
			return nil, err
		}

		destination := secret.Destination()
		for previous, existing := range resolved[:index] {
			previousDestination := existing.Destination()
			if !destinationsOverlap(destination, previousDestination) {
				continue
			}
			if destination == previousDestination {
				return nil, &Error{
					File:  c.File,
					Field: field,
					Message: fmt.Sprintf(
						"destination %q is already used by %s[%d]",
						destination,
						prefix,
						previous,
					),
				}
			}
			return nil, &Error{
				File:  c.File,
				Field: field,
				Message: fmt.Sprintf(
					"destination %q overlaps %s[%d] destination %q",
					destination,
					prefix,
					previous,
					previousDestination,
				),
			}
		}

		resolved[index] = secret
	}

	return resolved, nil
}

func resolveSecretDestination(secret *Secret) error {
	if secret.DestFile == "" && secret.DestDir == "" {
		if secret.Name == "." || secret.Name == ".." || strings.ContainsAny(secret.Name, `/\`) {
			return fmt.Errorf("secret name %q cannot be used as a destination", secret.Name)
		}
		secret.DestDir = path.Join(defaultSecretDir, secret.Name)
		return nil
	}

	if secret.DestFile != "" {
		destination, err := resolveSecretPath(secret.DestFile)
		if err != nil {
			return err
		}
		secret.DestFile = destination
		return nil
	}

	destination, err := resolveSecretPath(secret.DestDir)
	if err != nil {
		return err
	}
	secret.DestDir = destination
	return nil
}

func resolveSecretPath(value string) (string, error) {
	if path.IsAbs(value) {
		return path.Clean(value), nil
	}

	resolved := path.Join(defaultSecretRoot, value)
	if resolved != defaultSecretRoot && !strings.HasPrefix(resolved, defaultSecretRoot+"/") {
		return "", fmt.Errorf("destination %q resolves outside %s", value, defaultSecretRoot)
	}
	return resolved, nil
}

func (c *Config) validateSecretDestination(secret Secret, field string) error {
	destination := secret.Destination()
	if destination == "/" || destination == defaultSecretDir {
		return &Error{
			File:    c.File,
			Field:   field,
			Message: fmt.Sprintf("destination %q is reserved", destination),
		}
	}
	if _, ok := builtinSecretDestinations[destination]; ok {
		return &Error{
			File:    c.File,
			Field:   field,
			Message: fmt.Sprintf("destination %q is reserved", destination),
		}
	}
	for reserved := range builtinSecretDestinations {
		if strings.HasPrefix(reserved, destination+"/") {
			return &Error{
				File:    c.File,
				Field:   field,
				Message: fmt.Sprintf("destination %q shadows reserved destination %q", destination, reserved),
			}
		}
	}

	for _, repo := range c.Repos {
		repoDir := path.Join(defaultSecretRoot, repo.Dir)
		if destination == repoDir || strings.HasPrefix(destination, repoDir+"/") {
			return &Error{
				File:  c.File,
				Field: field,
				Message: fmt.Sprintf(
					"destination %q is inside repo directory %q",
					destination,
					repoDir,
				),
			}
		}
	}

	return nil
}

func mergeSecretLists(top, own []Secret, prefix string) ([]Secret, []string) {
	if len(top) == 0 && len(own) == 0 {
		return nil, nil
	}

	merged := make([]Secret, len(top))
	fields := make([]string, len(top))
	index := make(map[string]int, len(top))

	for position, secret := range top {
		merged[position] = secret
		fields[position] = fmt.Sprintf("secrets[%d]", position)
		index[secret.Name] = position
	}

	for position, secret := range own {
		field := fmt.Sprintf("%s.secrets[%d]", prefix, position)
		if previous, ok := index[secret.Name]; ok {
			merged[previous] = secret
			fields[previous] = field
			continue
		}
		index[secret.Name] = len(merged)
		merged = append(merged, secret)
		fields = append(fields, field)
	}

	return merged, fields
}

func destinationsOverlap(a, b string) bool {
	if a == b || a == "/" || b == "/" {
		return true
	}
	return strings.HasPrefix(a, b+"/") || strings.HasPrefix(b, a+"/")
}

func (c *Config) validateDuplicateSecretDestinations(secrets []Secret, fields []string) error {
	for index, secret := range secrets {
		destination := secret.Destination()
		for previous, existing := range secrets[:index] {
			previousDestination := existing.Destination()
			if !destinationsOverlap(destination, previousDestination) {
				continue
			}
			if destination == previousDestination {
				return &Error{
					File:  c.File,
					Field: fields[index],
					Message: fmt.Sprintf(
						"destination %q is already used by %s",
						destination,
						fields[previous],
					),
				}
			}
			return &Error{
				File:  c.File,
				Field: fields[index],
				Message: fmt.Sprintf(
					"destination %q overlaps %s destination %q",
					destination,
					fields[previous],
					previousDestination,
				),
			}
		}
	}
	return nil
}
