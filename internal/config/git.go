package config

import (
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

func (c *Config) resolveGit() error {
	if err := resolveGitValue(&c.Git.User.Name, c.Git.User.nameSet, DefaultGitUserName, c.File, "git.user.name"); err != nil {
		return err
	}
	return resolveGitValue(&c.Git.User.Email, c.Git.User.emailSet, DefaultGitUserEmail, c.File, "git.user.email")
}

func resolveGitValue(value *string, set bool, fallback, file, field string) error {
	if strings.TrimSpace(*value) == "" {
		if !set {
			*value = fallback
			return nil
		}
		return &Error{File: file, Field: field, Message: "must not be empty"}
	}
	return nil
}

func validateGitMappings(git Git, file string) error {
	if err := validateDisallowedInputMapping(file, "git.user.name", git.User.Name); err != nil {
		return err
	}
	return validateDisallowedInputMapping(file, "git.user.email", git.User.Email)
}
