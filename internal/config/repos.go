package config

import (
	"fmt"
	"net/url"
	"strings"

	"go.yaml.in/yaml/v3"
)

// Repo is one Git repository the work step clones before it runs a workflow.
type Repo struct {
	URI        string `yaml:"uri"`
	Dir        string `yaml:"dir"`
	WorkingDir bool   `yaml:"workingDir"`

	dirSet bool
}

// UnmarshalYAML records whether an entry sets dir, so an explicit empty value
// is not replaced by the default directory.
func (r *Repo) UnmarshalYAML(value *yaml.Node) error {
	type repo Repo
	var parsed repo
	if err := value.Decode(&parsed); err != nil {
		return err
	}
	*r = Repo(parsed)
	r.dirSet = hasMappingKey(value, "dir")
	if !r.dirSet && r.Dir == "" {
		if _, path, err := parseRepoURI(r.URI); err == nil {
			r.Dir = repoDirectory(path)
		}
	}
	return nil
}

func (c *Config) resolveRepos() error {
	owners := make(map[string]int, len(c.Repos))
	workingDirOwner := -1
	for index := range c.Repos {
		repo := &c.Repos[index]
		_, path, err := parseRepoURI(repo.URI)
		if err != nil {
			return &Error{
				File:    c.File,
				Field:   fmt.Sprintf("repos[%d].uri", index),
				Message: err.Error(),
			}
		}

		repo.URI = strings.TrimSpace(repo.URI)
		if !repo.dirSet && repo.Dir == "" {
			repo.Dir = repoDirectory(path)
		}
		if err := validateRepoDir(repo); err != nil {
			return &Error{
				File:    c.File,
				Field:   fmt.Sprintf("repos[%d].dir", index),
				Message: err.Error(),
			}
		}

		if previous, ok := owners[repo.Dir]; ok {
			return &Error{
				File:  c.File,
				Field: fmt.Sprintf("repos[%d].dir", index),
				Message: fmt.Sprintf(
					"repositories %q and %q both use dir %q",
					c.Repos[previous].URI,
					repo.URI,
					repo.Dir,
				),
			}
		}
		owners[repo.Dir] = index

		if repo.WorkingDir {
			if workingDirOwner >= 0 {
				return &Error{
					File:  c.File,
					Field: fmt.Sprintf("repos[%d].workingDir", index),
					Message: fmt.Sprintf(
						"repositories %q and %q both set workingDir to true",
						c.Repos[workingDirOwner].URI,
						repo.URI,
					),
				}
			}
			workingDirOwner = index
		}
	}
	return nil
}

func validateRepoDir(repo *Repo) error {
	switch {
	case repo.Dir == "":
		return fmt.Errorf("repository %q: dir is empty", repo.URI)
	case repo.Dir == "." || repo.Dir == "..":
		return fmt.Errorf("repository %q: dir %q is not a path segment", repo.URI, repo.Dir)
	case strings.ContainsAny(repo.Dir, `/\`):
		return fmt.Errorf("repository %q: dir %q contains a path separator", repo.URI, repo.Dir)
	}
	return nil
}

func parseRepoURI(raw string) (string, string, error) {
	uri := strings.TrimSpace(raw)
	if uri == "" {
		return "", "", fmt.Errorf("required")
	}

	if strings.Contains(uri, "://") {
		parsed, err := url.Parse(uri)
		if err != nil {
			return "", "", fmt.Errorf("invalid uri %q", raw)
		}
		return cleanRepoHostPath(parsed.Host, parsed.Path, raw)
	}

	if at := strings.Index(uri, "@"); at >= 0 {
		rest := uri[at+1:]
		if colon := strings.Index(rest, ":"); colon >= 0 {
			return cleanRepoHostPath(rest[:colon], rest[colon+1:], raw)
		}
	}

	host, path, found := strings.Cut(uri, "/")
	if !found {
		return "", "", fmt.Errorf("invalid uri %q: missing path", raw)
	}
	return cleanRepoHostPath(host, path, raw)
}

// SSHURL returns the SSH clone URL for the repository.
func (r Repo) SSHURL() (string, error) {
	host, path, err := parseRepoURI(r.URI)
	if err != nil {
		return "", err
	}
	return "git@" + host + ":" + path, nil
}

func cleanRepoHostPath(host, path, raw string) (string, string, error) {
	host = strings.Trim(host, "/")
	path = strings.Trim(path, "/")
	if host == "" {
		return "", "", fmt.Errorf("invalid uri %q: missing host", raw)
	}
	if path == "" {
		return "", "", fmt.Errorf("invalid uri %q: missing path", raw)
	}
	return host, path, nil
}

func repoDirectory(path string) string {
	path = strings.Trim(path, "/")
	segment := path[strings.LastIndex(path, "/")+1:]
	return strings.TrimSuffix(segment, ".git")
}
