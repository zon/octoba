package config

import "testing"

func TestRepoSSHURL(t *testing.T) {
	tests := []struct {
		uri  string
		want string
	}{
		{uri: "github.com/zon/octoba", want: "git@github.com:zon/octoba"},
		{uri: "github.com/zon/octoba.git", want: "git@github.com:zon/octoba.git"},
		{uri: "https://gitlab.com/group/project.git", want: "git@gitlab.com:group/project.git"},
		{uri: "ssh://git@github.com/zon/other", want: "git@github.com:zon/other"},
		{uri: "git@github.com:zon/other.git", want: "git@github.com:zon/other.git"},
	}

	for _, tt := range tests {
		t.Run(tt.uri, func(t *testing.T) {
			got, err := (Repo{URI: tt.uri}).SSHURL()
			if err != nil {
				t.Fatalf("SSHURL() error = %v", err)
			}
			if got != tt.want {
				t.Errorf("SSHURL() = %q, want %q", got, tt.want)
			}
		})
	}
}

func TestRepoSSHURLRejectsInvalidURI(t *testing.T) {
	if _, err := (Repo{URI: "github.com"}).SSHURL(); err == nil {
		t.Fatal("SSHURL() error = nil, want an invalid URI error")
	}
}
