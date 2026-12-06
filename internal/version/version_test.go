package version

import (
	"runtime/debug"
	"testing"
)

func TestGet(t *testing.T) {
	tests := []struct {
		name          string
		linkerVersion string
		moduleVersion string
		haveBuildInfo bool
		want          string
	}{
		{
			name:          "module version",
			moduleVersion: "v1.2.3",
			haveBuildInfo: true,
			want:          "v1.2.3",
		},
		{
			name:          "module version without v",
			moduleVersion: "1.2.3",
			haveBuildInfo: true,
			want:          "v1.2.3",
		},
		{
			name:          "module pseudo-version",
			moduleVersion: "v0.0.0-20261203211942-332711e1de5d+dirty",
			haveBuildInfo: true,
			want:          "dev",
		},
		{
			name:          "linker-set version",
			linkerVersion: "v4.5.6",
			moduleVersion: "(devel)",
			haveBuildInfo: true,
			want:          "v4.5.6",
		},
		{
			name:          "linker-set dev version",
			linkerVersion: "v1.3.0-d42",
			moduleVersion: "(devel)",
			haveBuildInfo: true,
			want:          "v1.3.0-d42",
		},
		{
			name:          "linker-set version without v",
			linkerVersion: "4.5.6",
			moduleVersion: "(devel)",
			haveBuildInfo: true,
			want:          "v4.5.6",
		},
		{
			name:          "no version",
			moduleVersion: "(devel)",
			haveBuildInfo: true,
			want:          "dev",
		},
		{
			name:          "empty module version",
			haveBuildInfo: true,
			want:          "dev",
		},
		{
			name: "no build info",
			want: "dev",
		},
		{
			name:          "linker version without build info",
			linkerVersion: "v4.5.6",
			want:          "v4.5.6",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			originalVersion := Version
			originalReadBuildInfo := readBuildInfo
			t.Cleanup(func() {
				Version = originalVersion
				readBuildInfo = originalReadBuildInfo
			})

			Version = tt.linkerVersion
			readBuildInfo = func() (*debug.BuildInfo, bool) {
				if !tt.haveBuildInfo {
					return nil, false
				}
				return &debug.BuildInfo{
					Main: debug.Module{Version: tt.moduleVersion},
				}, true
			}

			if got := Get(); got != tt.want {
				t.Errorf("Get() = %q, want %q", got, tt.want)
			}
		})
	}
}
