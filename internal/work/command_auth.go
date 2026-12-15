package work

import (
	"context"
	"fmt"

	"github.com/zon/octoba/internal/config"
)

type commandAuth struct {
	token string
	host  string
}

func mintCommandAuth(ctx context.Context, tokens TokenSource, repos []config.Repo) (*commandAuth, error) {
	repo, ok := commandAuthRepo(repos)
	if !ok {
		return nil, nil
	}
	if tokens == nil {
		return nil, fmt.Errorf("command repository %q: GitHub App credentials are missing", repo.URI)
	}

	token, err := tokens.Token(ctx, repo)
	if err != nil {
		return nil, fmt.Errorf("mint command token for %q: %w", repo.URI, err)
	}
	host, _, err := repo.HostPath()
	if err != nil {
		return nil, fmt.Errorf("command repository %q: %w", repo.URI, err)
	}
	return &commandAuth{token: token, host: host}, nil
}

func commandAuthRepo(repos []config.Repo) (config.Repo, bool) {
	var first config.Repo
	found := false
	for _, repo := range repos {
		_, transport, err := repo.CloneURL()
		if err != nil || transport != config.HTTPSTransport {
			continue
		}
		if repo.WorkingDir {
			return repo, true
		}
		if !found {
			first = repo
			found = true
		}
	}
	return first, found
}

func commandAuthEnvironment(environment []string, auth *commandAuth) []string {
	environment = removeEnvironment(environment, "GH_TOKEN")
	environment = removeEnvironment(environment, "GITHUB_TOKEN")
	environment = removeEnvironment(environment, "GH_HOST")
	environment = removeEnvironment(environment, "GH_ENTERPRISE_TOKEN")
	environment = removeEnvironment(environment, "GH_CONFIG_DIR")
	if auth == nil {
		return environment
	}

	if auth.host == "github.com" {
		environment = setEnvironment(environment, "GH_TOKEN", auth.token)
	} else {
		environment = setEnvironment(environment, "GH_HOST", auth.host)
		environment = setEnvironment(environment, "GH_ENTERPRISE_TOKEN", auth.token)
	}
	return configureCredentialHelper(environment, auth.host)
}
