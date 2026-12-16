package webhooks

import (
	"fmt"
	"sort"

	"go.yaml.in/yaml/v4"
)

const (
	// RoutesConfigMapName is the name of the controller-managed routes ConfigMap.
	RoutesConfigMapName = "webhook-routes"
	// RoutesConfigMapKey holds the routes YAML in the ConfigMap.
	RoutesConfigMapKey = "routes.yaml"
)

// RouteConfig is the document stored in the webhook-routes ConfigMap.
type RouteConfig struct {
	Routes []Route `yaml:"routes" json:"routes"`
}

// Route holds the webhook list for one repository.
type Route struct {
	URI      string         `yaml:"uri" json:"uri"`
	Webhooks []RouteWebhook `yaml:"webhooks,omitempty" json:"webhooks,omitempty"`
}

// RouteWebhook is one webhook target for a repository.
type RouteWebhook struct {
	Subject string   `yaml:"subject" json:"subject"`
	Events  []string `yaml:"events,omitempty" json:"events,omitempty"`
	Filters Filters  `yaml:"filters,omitempty" json:"filters,omitempty"`
}

// ParseRoutes reads routes from the YAML document. It accepts either the
// RouteConfig wrapper or a top-level list of routes.
func ParseRoutes(data []byte) ([]Route, error) {
	var document yaml.Node
	if err := yaml.Unmarshal(data, &document); err != nil {
		return nil, err
	}
	if len(document.Content) == 0 {
		return nil, nil
	}

	root := document.Content[0]
	switch root.Kind {
	case yaml.SequenceNode:
		var routes []Route
		if err := root.Decode(&routes); err != nil {
			return nil, err
		}
		return routes, nil
	case yaml.MappingNode:
		var config RouteConfig
		if err := root.Decode(&config); err != nil {
			return nil, err
		}
		if config.Routes != nil {
			return config.Routes, nil
		}
		if hasMappingKey(root, "routes") {
			return nil, nil
		}
		var keyed map[string]Route
		if err := root.Decode(&keyed); err == nil {
			routes := make([]Route, 0, len(keyed))
			for uri, route := range keyed {
				if route.URI == "" {
					route.URI = uri
				}
				routes = append(routes, route)
			}
			sort.Slice(routes, func(left, right int) bool {
				return routes[left].URI < routes[right].URI
			})
			return routes, nil
		}
		return config.Routes, nil
	default:
		return nil, fmt.Errorf("routes: expected a list or mapping")
	}
}

// MarshalRoutes encodes routes for the routes ConfigMap key.
func MarshalRoutes(routes []Route) ([]byte, error) {
	if routes == nil {
		routes = []Route{}
	}
	sort.SliceStable(routes, func(left, right int) bool {
		return routes[left].URI < routes[right].URI
	})
	return yaml.Marshal(RouteConfig{Routes: routes})
}

func hasMappingKey(node *yaml.Node, key string) bool {
	for index := 0; index+1 < len(node.Content); index += 2 {
		if node.Content[index].Value == key {
			return true
		}
	}
	return false
}
