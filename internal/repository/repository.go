// Package repository identifies the repository Octoba manages.
package repository

import (
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"net/url"
	"os/exec"
	"strings"
)

const (
	maxIdentifierLength = 63
	hashLength          = 8
)

// Identity is the repository identifier and the value kept for the
// octoba.io/repo annotation.
type Identity struct {
	Identifier string
	Annotation string
}

// Resolve derives the repository identity from explicit, or from the Git
// origin under root when explicit is empty.
func Resolve(root, explicit string) (Identity, error) {
	source := strings.TrimSpace(explicit)
	if source == "" {
		origin, err := gitOrigin(root)
		if err != nil {
			return Identity{}, err
		}
		source = origin
	}

	host, path, err := split(source)
	if err != nil {
		return Identity{}, err
	}

	normalized := normalize(path)
	if normalized == "" {
		return Identity{}, fmt.Errorf("invalid repository %q: path has no alphanumeric characters", source)
	}

	full := host + "/" + path
	return Identity{
		Identifier: identifier(normalized, full),
		Annotation: full,
	}, nil
}

func gitOrigin(root string) (string, error) {
	cmd := exec.Command("git", "-C", root, "config", "--get", "remote.origin.url")
	output, err := cmd.Output()
	if err != nil {
		return "", fmt.Errorf("read Git origin: %w", err)
	}

	origin := strings.TrimSpace(string(output))
	if origin == "" {
		return "", errors.New("read Git origin: remote.origin.url is empty")
	}
	return origin, nil
}

func split(source string) (string, string, error) {
	if strings.Contains(source, "://") {
		return splitURL(source)
	}

	if host, path, ok := splitSCP(source); ok {
		return clean(host, path)
	}

	slash := strings.Index(source, "/")
	if slash < 0 {
		return "", "", fmt.Errorf("invalid repository %q: missing path", source)
	}
	return clean(source[:slash], source[slash+1:])
}

func splitURL(source string) (string, string, error) {
	parsed, err := url.Parse(source)
	if err != nil {
		return "", "", fmt.Errorf("invalid repository %q: %w", source, err)
	}
	if parsed.Host == "" {
		return "", "", fmt.Errorf("invalid repository %q: missing host", source)
	}
	return clean(parsed.Host, parsed.Path)
}

func splitSCP(source string) (string, string, bool) {
	colon := strings.Index(source, ":")
	if colon <= 0 {
		return "", "", false
	}
	if slash := strings.Index(source, "/"); slash >= 0 && slash < colon {
		return "", "", false
	}

	host := source[:colon]
	if at := strings.LastIndex(host, "@"); at >= 0 {
		host = host[at+1:]
	}
	if host == "" {
		return "", "", false
	}
	return host, source[colon+1:], true
}

func clean(host, path string) (string, string, error) {
	host = strings.ToLower(strings.Trim(host, "/"))
	path = strings.Trim(path, "/")
	path = strings.TrimSuffix(path, ".git")
	path = strings.Trim(path, "/")

	if host == "" {
		return "", "", errors.New("invalid repository: missing host")
	}
	if path == "" {
		return "", "", errors.New("invalid repository: missing path")
	}
	return host, path, nil
}

func normalize(path string) string {
	var normalized strings.Builder
	normalized.Grow(len(path))

	for _, char := range strings.ToLower(path) {
		if (char >= 'a' && char <= 'z') || (char >= '0' && char <= '9') {
			normalized.WriteRune(char)
			continue
		}
		normalized.WriteByte('-')
	}

	return strings.Trim(normalized.String(), "-")
}

func identifier(normalizedPath, full string) string {
	maxPathLength := maxIdentifierLength - 1 - hashLength
	if len(normalizedPath) > maxPathLength {
		normalizedPath = strings.TrimRight(normalizedPath[:maxPathLength], "-")
	}

	return normalizedPath + "-" + shortHash(full)
}

func shortHash(value string) string {
	sum := sha256.Sum256([]byte(value))
	return hex.EncodeToString(sum[:])[:hashLength]
}
