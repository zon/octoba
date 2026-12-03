package apply

// RenderConsumerName is the deterministic durable consumer name for a config file.
func RenderConsumerName(identifier, configName string) string {
	return ConsumerPrefix + shortNameHash(identifier+"/"+configName)
}

// RenderStateConfigMapName is the deterministic dispatcher state ConfigMap name
// for a config file.
func RenderStateConfigMapName(identifier, configName string) string {
	return RenderConsumerName(identifier, configName) + stateConfigMapSuffix
}
