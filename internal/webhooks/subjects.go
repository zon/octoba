package webhooks

import (
	"net/url"
	"sort"
	"strings"
)

// StreamSubjects returns every stream subject the config needs: for each repo
// and event, github.<path>.<event>, or github.<path>.> when the repo has no
// events. It returns the subjects once each in sorted order.
func (c *Config) StreamSubjects() []string {
	if c == nil {
		return nil
	}

	seen := make(map[string]struct{})
	for _, repo := range c.Repos {
		path := repoSubjectPath(repo.URI)
		if len(repo.Events) == 0 {
			seen["github."+path+".>"] = struct{}{}
			continue
		}
		for _, event := range repo.Events {
			seen["github."+path+"."+event] = struct{}{}
		}
	}

	subjects := make([]string, 0, len(seen))
	for subject := range seen {
		subjects = append(subjects, subject)
	}
	sort.Strings(subjects)
	return subjects
}

func repoSubjectPath(uri string) string {
	_, path, _ := strings.Cut(uri, "/")
	path = strings.ReplaceAll(url.PathEscape(path), "%2F", "/")
	return strings.ReplaceAll(path, ".", "%2E")
}
