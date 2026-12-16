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
		{uri: "ssh://git@github.com:2222/zon/other", want: "ssh://git@github.com:2222/zon/other"},
		{uri: "ssh://git@[::1]:2222/zon/other", want: "ssh://git@[::1]:2222/zon/other"},
		{uri: "git@github.com:zon/other.git", want: "git@github.com:zon/other.git"},
		{uri: "git@[::1]:zon/other", want: "git@[::1]:zon/other"},
		{uri: "https://github.com/org/my%20other", want: "ssh://git@github.com/org/my%20other"},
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

func TestRepoCloneURL(t *testing.T) {
	tests := []struct {
		uri           string
		wantURL       string
		wantTransport Transport
	}{
		{uri: "github.com/zon/octoba", wantURL: "git@github.com:zon/octoba", wantTransport: TransportSSH},
		{uri: "git@github.com:zon/octoba.git", wantURL: "git@github.com:zon/octoba.git", wantTransport: TransportSSH},
		{uri: "ssh://git@github.com/zon/octoba", wantURL: "git@github.com:zon/octoba", wantTransport: TransportSSH},
		{uri: "ssh://git@github.com:2222/zon/octoba", wantURL: "ssh://git@github.com:2222/zon/octoba", wantTransport: TransportSSH},
		{uri: "ssh://git@[::1]:2222/zon/octoba", wantURL: "ssh://git@[::1]:2222/zon/octoba", wantTransport: TransportSSH},
		{uri: "host:2222/zon/octoba", wantURL: "ssh://git@host:2222/zon/octoba", wantTransport: TransportSSH},
		{uri: "https://github.com/zon/octoba", wantURL: "https://github.com/zon/octoba", wantTransport: TransportHTTPS},
		{uri: "https://github.example.com/zon/octoba.git", wantURL: "https://github.example.com/zon/octoba.git", wantTransport: TransportHTTPS},
		{uri: "https://github.com/zon/my%20octoba", wantURL: "https://github.com/zon/my%20octoba", wantTransport: TransportHTTPS},
		{uri: "https://github.com/zon/my%2Foctoba", wantURL: "https://github.com/zon/my%2Foctoba", wantTransport: TransportHTTPS},
		{uri: "https://github.com:8443/zon/octoba", wantURL: "https://github.com:8443/zon/octoba", wantTransport: TransportHTTPS},
	}

	for _, tt := range tests {
		t.Run(tt.uri, func(t *testing.T) {
			gotURL, gotTransport, err := (Repo{URI: tt.uri}).CloneURL()
			if err != nil {
				t.Fatalf("CloneURL() error = %v", err)
			}
			if gotURL != tt.wantURL {
				t.Errorf("CloneURL() = %q, want %q", gotURL, tt.wantURL)
			}
			if gotTransport != tt.wantTransport {
				t.Errorf("CloneURL() transport = %q, want %q", gotTransport, tt.wantTransport)
			}
		})
	}
}

func TestRepoHostPath(t *testing.T) {
	tests := []struct {
		uri      string
		wantHost string
		wantPath string
	}{
		{uri: "github.com/zon/octoba", wantHost: "github.com", wantPath: "zon/octoba"},
		{uri: "https://github.com/zon/octoba.git", wantHost: "github.com", wantPath: "zon/octoba.git"},
		{uri: "https://github.example.com/zon/octoba", wantHost: "github.example.com", wantPath: "zon/octoba"},
		{uri: "ssh://git@github.com/zon/octoba", wantHost: "github.com", wantPath: "zon/octoba"},
		{uri: "ssh://git@github.com:2222/zon/octoba", wantHost: "github.com:2222", wantPath: "zon/octoba"},
		{uri: "https://github.com/zon/my%20octoba", wantHost: "github.com", wantPath: "zon/my octoba"},
		{uri: "git@[::1]:zon/octoba", wantHost: "[::1]", wantPath: "zon/octoba"},
		{uri: "host/org/repo@v1:x", wantHost: "host", wantPath: "org/repo@v1:x"},
	}

	for _, tt := range tests {
		t.Run(tt.uri, func(t *testing.T) {
			host, path, err := (Repo{URI: tt.uri}).HostPath()
			if err != nil {
				t.Fatalf("HostPath() error = %v", err)
			}
			if host != tt.wantHost || path != tt.wantPath {
				t.Errorf("HostPath() = %q, %q, want %q, %q", host, path, tt.wantHost, tt.wantPath)
			}
		})
	}
}
