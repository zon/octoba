package config

import (
	"fmt"
	"net/url"
	"strconv"
	"strings"

	"go.yaml.in/yaml/v4"
)

// Transport is how the work step clones a repository.
type Transport string

const (
	// SSHTransport clones over SSH.
	SSHTransport Transport = "ssh"
	// HTTPSTransport clones over HTTPS.
	HTTPSTransport Transport = "https"

	// TransportSSH and TransportHTTPS are aliases for the transport values.
	TransportSSH   = SSHTransport
	TransportHTTPS = HTTPSTransport
)

// Repo is one Git repository the work step clones before it runs a workflow.
type Repo struct {
	URI                  string    `yaml:"uri" json:"uri"`
	Dir                  string    `yaml:"dir" json:"dir"`
	Branch               string    `yaml:"branch,omitempty" json:"branch,omitempty"`
	WorkingDir           bool      `yaml:"workingDir" json:"workingDir,omitempty"`
	GitHubInstallationID string    `yaml:"githubInstallationId,omitempty" json:"githubInstallationId,omitempty"`
	Transport            Transport `yaml:"-" json:"-"`

	dirSet            bool
	installationIDSet bool
}

// UnmarshalYAML accepts a repository URI string or a repo object. It records
// whether an entry sets dir or githubInstallationId, so an explicit empty value
// is not treated as an omitted field.
func (r *Repo) UnmarshalYAML(value *yaml.Node) error {
	switch value.Kind {
	case yaml.ScalarNode:
		var uri string
		if err := value.Decode(&uri); err != nil {
			return err
		}
		r.URI = uri
		return nil
	case yaml.MappingNode:
		type repo Repo
		var parsed repo
		if err := value.Decode(&parsed); err != nil {
			return err
		}
		*r = Repo(parsed)
		r.dirSet = hasMappingKey(value, "dir")
		r.installationIDSet = hasMappingKey(value, "githubInstallationId")
		if location, err := parseRepoURI(r.URI); err == nil {
			r.Transport = location.transport
			if !r.dirSet && r.Dir == "" {
				r.Dir = repoDirectory(location.path)
			}
		}
		return nil
	default:
		return fmt.Errorf("repository must be a URI string or an object")
	}
}

func (c *Config) resolveRepos() error {
	owners := make(map[string]int, len(c.Repos))
	workingDirOwner := -1
	for index := range c.Repos {
		repo := &c.Repos[index]
		location, err := parseRepoURI(repo.URI)
		if err != nil {
			return &Error{
				File:    c.File,
				Field:   fmt.Sprintf("repos[%d].uri", index),
				Message: err.Error(),
			}
		}

		repo.URI = strings.TrimSpace(repo.URI)
		repo.Branch = strings.TrimSpace(repo.Branch)
		repo.Transport = location.transport
		if !repo.dirSet && repo.Dir == "" {
			repo.Dir = repoDirectory(location.path)
		}
		if err := validateRepoDir(repo); err != nil {
			return &Error{
				File:    c.File,
				Field:   fmt.Sprintf("repos[%d].dir", index),
				Message: err.Error(),
			}
		}
		if err := validateGitHubInstallationID(repo); err != nil {
			return &Error{
				File:    c.File,
				Field:   fmt.Sprintf("repos[%d].githubInstallationId", index),
				Message: err.Error(),
			}
		}

		dirKey := strings.ToLower(repo.Dir)
		if previous, ok := owners[dirKey]; ok {
			return &Error{
				File:  c.File,
				Field: fmt.Sprintf("repos[%d].dir", index),
				Message: fmt.Sprintf(
					"repositories %q and %q both use dir %q",
					redactRepoURI(c.Repos[previous].URI),
					redactRepoURI(repo.URI),
					repo.Dir,
				),
			}
		}
		owners[dirKey] = index

		if repo.WorkingDir {
			if workingDirOwner >= 0 {
				return &Error{
					File:  c.File,
					Field: fmt.Sprintf("repos[%d].workingDir", index),
					Message: fmt.Sprintf(
						"repositories %q and %q both set workingDir to true",
						redactRepoURI(c.Repos[workingDirOwner].URI),
						redactRepoURI(repo.URI),
					),
				}
			}
			workingDirOwner = index
		}
	}
	return nil
}

func validateGitHubInstallationID(repo *Repo) error {
	if !repo.installationIDSet && repo.GitHubInstallationID == "" {
		return nil
	}
	if repo.Transport != HTTPSTransport {
		return fmt.Errorf("githubInstallationId is only allowed on HTTPS repositories")
	}

	id, err := strconv.ParseInt(strings.TrimSpace(repo.GitHubInstallationID), 10, 64)
	if err != nil || id <= 0 {
		return fmt.Errorf("githubInstallationId must be a positive integer, got %q", repo.GitHubInstallationID)
	}
	repo.GitHubInstallationID = strconv.FormatInt(id, 10)
	return nil
}

func validateRepoDir(repo *Repo) error {
	switch {
	case repo.Dir == "":
		return fmt.Errorf("repository %q: dir is empty", redactRepoURI(repo.URI))
	case repo.Dir != strings.TrimSpace(repo.Dir):
		return fmt.Errorf("repository %q: dir %q has leading or trailing whitespace", redactRepoURI(repo.URI), repo.Dir)
	case repo.Dir == "." || repo.Dir == "..":
		return fmt.Errorf("repository %q: dir %q is not a path segment", redactRepoURI(repo.URI), repo.Dir)
	case strings.ContainsAny(repo.Dir, `/\`):
		return fmt.Errorf("repository %q: dir %q contains a path separator", redactRepoURI(repo.URI), repo.Dir)
	}
	return nil
}

type repoLocation struct {
	host      string
	path      string
	transport Transport
	cloneURL  string
	sshURL    string
}

func parseRepoURI(raw string) (repoLocation, error) {
	uri := strings.TrimSpace(raw)
	if uri == "" {
		return repoLocation{}, fmt.Errorf("required")
	}

	if strings.Contains(uri, "://") {
		parsed, err := url.Parse(uri)
		if err != nil {
			return repoLocation{}, fmt.Errorf("invalid uri %q", redactRepoURI(raw))
		}

		var transport Transport
		switch strings.ToLower(parsed.Scheme) {
		case "ssh":
			transport = SSHTransport
		case "https":
			transport = HTTPSTransport
		default:
			return repoLocation{}, fmt.Errorf("invalid uri %q: unsupported scheme %q", redactRepoURI(raw), parsed.Scheme)
		}

		host, path, err := cleanRepoHostPath(parsed.Host, parsed.Path, raw)
		if err != nil {
			return repoLocation{}, err
		}
		if err := validateRepoURL(parsed, transport, raw); err != nil {
			return repoLocation{}, err
		}
		escapedPath := strings.Trim(parsed.EscapedPath(), "/")
		location := repoLocation{
			host:      host,
			path:      path,
			transport: transport,
			sshURL:    sshCloneURL(host, path, escapedPath),
		}
		if transport == HTTPSTransport {
			location.cloneURL = httpsCloneURL(host, path, escapedPath)
		} else {
			location.cloneURL = location.sshURL
		}
		return location, nil
	}

	if at := strings.Index(uri, "@"); at >= 0 {
		if slash := strings.Index(uri, "/"); slash < 0 || slash > at {
			if host, path, ok := cutSCPHostPath(uri[at+1:]); ok {
				host, path, err := cleanRepoHostPath(host, path, raw)
				if err != nil {
					return repoLocation{}, err
				}
				return newSSHLocation(host, path), nil
			}
		}
	}

	host, path, found := strings.Cut(uri, "/")
	if !found {
		return repoLocation{}, fmt.Errorf("invalid uri %q: missing path", redactRepoURI(raw))
	}
	host, path, err := cleanRepoHostPath(host, path, raw)
	if err != nil {
		return repoLocation{}, err
	}
	return newSSHLocation(host, path), nil
}

func validateRepoURL(parsed *url.URL, transport Transport, raw string) error {
	if parsed.User != nil && !(transport == SSHTransport && parsed.User.String() == "git") {
		return fmt.Errorf("invalid uri %q: userinfo is not allowed", redactRepoURI(raw))
	}
	if parsed.RawQuery != "" || parsed.ForceQuery {
		return fmt.Errorf("invalid uri %q: query is not allowed", redactRepoURI(raw))
	}
	if parsed.Fragment != "" || parsed.RawFragment != "" {
		return fmt.Errorf("invalid uri %q: fragment is not allowed", redactRepoURI(raw))
	}
	return nil
}

func newSSHLocation(host, path string) repoLocation {
	sshURL := sshCloneURL(host, path, path)
	return repoLocation{
		host:      host,
		path:      path,
		transport: SSHTransport,
		cloneURL:  sshURL,
		sshURL:    sshURL,
	}
}

func httpsCloneURL(host, path, escapedPath string) string {
	return (&url.URL{
		Scheme:  "https",
		Host:    host,
		Path:    "/" + path,
		RawPath: "/" + escapedPath,
	}).String()
}

func sshCloneURL(host, path, escapedPath string) string {
	if !hostHasPort(host) && escapedPath == path {
		return "git@" + host + ":" + path
	}
	return (&url.URL{
		Scheme:  "ssh",
		User:    url.User("git"),
		Host:    host,
		Path:    "/" + path,
		RawPath: "/" + escapedPath,
	}).String()
}

func hostHasPort(host string) bool {
	if !strings.HasPrefix(host, "[") {
		return strings.Contains(host, ":")
	}
	_, rest, found := strings.Cut(host, "]")
	return found && strings.HasPrefix(rest, ":")
}

// SSHURL returns the SSH clone URL for the repository.
func (r Repo) SSHURL() (string, error) {
	location, err := parseRepoURI(r.URI)
	if err != nil {
		return "", err
	}
	return location.sshURL, nil
}

// CloneURL returns the clone URL for the repository and its transport.
func (r Repo) CloneURL() (string, Transport, error) {
	location, err := parseRepoURI(r.URI)
	if err != nil {
		return "", "", err
	}
	return location.cloneURL, location.transport, nil
}

// HostPath returns the host and path for the repository URI.
func (r Repo) HostPath() (string, string, error) {
	location, err := parseRepoURI(r.URI)
	if err != nil {
		return "", "", err
	}
	return location.host, location.path, nil
}

func cutSCPHostPath(rest string) (string, string, bool) {
	if strings.HasPrefix(rest, "[") {
		end := strings.Index(rest, "]")
		if end < 0 || !strings.HasPrefix(rest[end+1:], ":") {
			return "", "", false
		}
		return rest[:end+1], rest[end+2:], true
	}
	host, path, found := strings.Cut(rest, ":")
	if !found || strings.Contains(host, "/") {
		return "", "", false
	}
	return host, path, true
}

func cleanRepoHostPath(host, path, raw string) (string, string, error) {
	host = strings.Trim(host, "/")
	path = strings.Trim(path, "/")
	if host == "" {
		return "", "", fmt.Errorf("invalid uri %q: missing host", redactRepoURI(raw))
	}
	if path == "" {
		return "", "", fmt.Errorf("invalid uri %q: missing path", redactRepoURI(raw))
	}
	return host, path, nil
}

func redactRepoURI(raw string) string {
	uri := strings.TrimSpace(raw)
	if strings.Contains(uri, "://") {
		parsed, err := url.Parse(uri)
		if err != nil {
			return "***"
		}
		parsed.User = nil
		parsed.RawQuery = ""
		parsed.ForceQuery = false
		parsed.Fragment = ""
		parsed.RawFragment = ""
		return parsed.String()
	}

	if index := strings.IndexAny(uri, "?#"); index >= 0 {
		uri = uri[:index]
	}
	if at := strings.Index(uri, "@"); at >= 0 {
		if slash := strings.Index(uri, "/"); slash < 0 || at < slash {
			uri = uri[at+1:]
		}
	}
	return uri
}

func repoDirectory(path string) string {
	path = strings.Trim(path, "/")
	segment := path[strings.LastIndex(path, "/")+1:]
	return strings.TrimSuffix(segment, ".git")
}
