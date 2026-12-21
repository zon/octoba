package bootstrap

import (
	"fmt"
	"strconv"
	"strings"
	"time"

	"github.com/nats-io/nats.go"
)

const (
	minimumNATSMajor = 2
	minimumNATSMinor = 15
	minimumNATSPatch = 4
)

// NATSClient is the subset of a NATS connection that Octoba needs.
type NATSClient interface {
	ServerVersion() string
	StreamInfo(name string) (*nats.StreamInfo, error)
	UpdateStream(config *nats.StreamConfig, options ...nats.JSOpt) (*nats.StreamInfo, error)
	Close()
}

// ValidateNATS rejects a server, stream, or stream limits that Octoba cannot use.
func ValidateNATS(client NATSClient, stream string, dispatchTimeout time.Duration) error {
	if err := validateServerVersion(client.ServerVersion()); err != nil {
		return err
	}

	info, err := client.StreamInfo(stream)
	if err != nil {
		return fmt.Errorf("stream %q: %w", stream, err)
	}
	if info == nil {
		return fmt.Errorf("stream %q: not found", stream)
	}

	return validateStream(stream, info.Config, dispatchTimeout)
}

func validateServerVersion(version string) error {
	major, minor, patch, ok := parseServerVersion(version)
	if !ok {
		return fmt.Errorf("NATS server version %q: cannot parse", version)
	}
	if major < minimumNATSMajor || (major == minimumNATSMajor && (minor < minimumNATSMinor || (minor == minimumNATSMinor && patch < minimumNATSPatch))) {
		return fmt.Errorf("NATS server version %q: requires 2.15.4 or later", version)
	}
	return nil
}

func parseServerVersion(version string) (int, int, int, bool) {
	core := strings.TrimPrefix(strings.TrimSpace(version), "v")
	if index := strings.IndexAny(core, "-+"); index >= 0 {
		core = core[:index]
	}

	parts := strings.Split(core, ".")
	if len(parts) < 2 {
		return 0, 0, 0, false
	}
	major, err := strconv.Atoi(parts[0])
	if err != nil {
		return 0, 0, 0, false
	}
	minor, err := strconv.Atoi(parts[1])
	if err != nil {
		return 0, 0, 0, false
	}
	patch := 0
	if len(parts) >= 3 {
		patch, err = strconv.Atoi(parts[2])
		if err != nil {
			return 0, 0, 0, false
		}
	}
	return major, minor, patch, true
}

func validateStream(name string, config nats.StreamConfig, dispatchTimeout time.Duration) error {
	if config.Retention != nats.LimitsPolicy {
		return fmt.Errorf("stream %q retention %s: must be limits", name, config.Retention)
	}
	if config.MaxAge != 0 && config.MaxAge <= dispatchTimeout {
		return fmt.Errorf("stream %q max_age %s: must exceed dispatch timeout %s", name, config.MaxAge, dispatchTimeout)
	}
	if config.Duplicates < dispatchTimeout {
		return fmt.Errorf("stream %q duplicate_window %s: must be at least dispatch timeout %s", name, config.Duplicates, dispatchTimeout)
	}
	if config.MaxAge != 0 && config.Duplicates > config.MaxAge {
		return fmt.Errorf("stream %q duplicate_window %s: must not exceed max_age %s", name, config.Duplicates, config.MaxAge)
	}
	return nil
}
