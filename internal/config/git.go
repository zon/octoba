package config

import (
	"encoding/json"
	"strings"

	"go.yaml.in/yaml/v4"
)

const (
	// DefaultGitUserName is the Git author and committer name when git.user.name is omitted.
	DefaultGitUserName = "ralph-zon[bot]"
	// DefaultGitUserEmail is the Git author and committer email when git.user.email is omitted.
	DefaultGitUserEmail = "ralph-zon[bot]@users.noreply.github.com"
)

// Git configures the Git author and committer identity for workflow commands.
type Git struct {
	User GitUser `yaml:"user" json:"user"`
}

// GitUser holds the Git author and committer name and email.
type GitUser struct {
	Name  string `yaml:"name" json:"name"`
	Email string `yaml:"email" json:"email"`

	nameSet  bool
	emailSet bool
}

// UnmarshalYAML records whether name and email are set, so an explicit empty
// value is rejected instead of falling back to the default.
func (u *GitUser) UnmarshalYAML(value *yaml.Node) error {
	type gitUser GitUser
	var parsed gitUser
	if err := value.Decode(&parsed); err != nil {
		return err
	}
	*u = GitUser(parsed)
	u.nameSet = hasMappingKey(value, "name")
	u.emailSet = hasMappingKey(value, "email")
	return nil
}

// UnmarshalJSON records whether name and email are set, so an explicit empty
// value is rejected instead of falling back to the default.
func (u *GitUser) UnmarshalJSON(data []byte) error {
	type gitUser GitUser
	var parsed gitUser
	if err := json.Unmarshal(data, &parsed); err != nil {
		return err
	}
	*u = GitUser(parsed)
	var fields map[string]json.RawMessage
	if err := json.Unmarshal(data, &fields); err != nil {
		return err
	}
	_, u.nameSet = fields["name"]
	_, u.emailSet = fields["email"]
	return nil
}

// Resolve fills omitted identity fields with defaults and rejects set empty
// values. Field errors name fields under fieldPrefix.
func (u *GitUser) Resolve(fieldPrefix string) error {
	if err := resolveGitValue(&u.Name, u.nameSet, DefaultGitUserName, fieldPrefix+".name"); err != nil {
		return err
	}
	return resolveGitValue(&u.Email, u.emailSet, DefaultGitUserEmail, fieldPrefix+".email")
}

func (c *Config) resolveGit() error {
	if err := c.Git.User.Resolve("git.user"); err != nil {
		if configErr, ok := err.(*Error); ok {
			configErr.File = c.File
		}
		return err
	}
	return nil
}

func resolveGitValue(value *string, set bool, fallback, field string) error {
	if strings.TrimSpace(*value) == "" {
		if !set && *value == "" {
			*value = fallback
			return nil
		}
		return &Error{Field: field, Message: "must not be empty"}
	}
	return nil
}

func validateGitMappings(git Git, file string) error {
	if err := validateDisallowedInputMapping(file, "git.user.name", git.User.Name); err != nil {
		return err
	}
	return validateDisallowedInputMapping(file, "git.user.email", git.User.Email)
}
