package cli

// connectionURL returns the URL a command uses for its own NATS connection.
// The cluster config URL stays in place for rendered resources.
func connectionURL(configURL, override string) string {
	if override != "" {
		return override
	}
	return configURL
}
