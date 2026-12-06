// Package version reports the version of the running build.
package version

import (
	"regexp"
	"runtime/debug"
)

const devVersion = "dev"

var releasePattern = regexp.MustCompile(`^v(0|[1-9][0-9]*)\.(0|[1-9][0-9]*)\.(0|[1-9][0-9]*)(-d[1-9][0-9]*)?$`)

// Version is set at build time with the linker flag
// -X github.com/zon/octoba/internal/version.Version=<version>.
var Version string

var readBuildInfo = debug.ReadBuildInfo

// Get returns the version of the running build.
func Get() string {
	info, ok := readBuildInfo()
	if !ok {
		return resolve(Version, "")
	}
	return resolve(Version, info.Main.Version)
}

func resolve(linkerVersion, moduleVersion string) string {
	if linkerVersion != "" {
		return releaseVersion(linkerVersion)
	}
	return releaseVersion(moduleVersion)
}

func releaseVersion(value string) string {
	if value == "" || value == "(devel)" {
		return devVersion
	}
	if value[0] >= '0' && value[0] <= '9' {
		value = "v" + value
	}
	if !releasePattern.MatchString(value) {
		return devVersion
	}
	return value
}
