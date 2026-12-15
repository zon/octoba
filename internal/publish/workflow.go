package publish

import (
	"encoding/base64"
	"fmt"
	"time"

	"github.com/zon/octoba/internal/apply"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/runtime/schema"
)

const (
	// WorkflowAPIVersion is the Argo Workflows API version.
	WorkflowAPIVersion = "argoproj.io/v1alpha1"
	// WorkflowKind is the Argo Workflows Workflow kind.
	WorkflowKind = "Workflow"
	// WorkflowGenerateName prefixes each publish Workflow name.
	WorkflowGenerateName = "octoba-publish-"
	// SubjectEnv carries the literal NATS subject in the publish container.
	SubjectEnv = "OCTOBA_PUBLISH_SUBJECT"
	// PayloadEnv carries the base64-encoded message payload in the publish container.
	PayloadEnv = "OCTOBA_PUBLISH_PAYLOAD"

	natsMountPath = "/etc/octoba/nats"
)

var workflowResource = schema.GroupVersionResource{
	Group:    "argoproj.io",
	Version:  "v1alpha1",
	Resource: "workflows",
}

func encodePayload(data []byte) string {
	return base64.StdEncoding.EncodeToString(data)
}

func decodePayload(value string) ([]byte, error) {
	if value == "" {
		return nil, nil
	}
	data, err := base64.StdEncoding.DecodeString(value)
	if err != nil {
		return nil, fmt.Errorf("decode %s: %w", PayloadEnv, err)
	}
	return data, nil
}

func renderWorkflow(
	args Args,
	match matchedTrigger,
	cluster *apply.ClusterConfig,
	data []byte,
) (*unstructured.Unstructured, error) {
	image, err := workflowImage(args.Subject, match)
	if err != nil {
		return nil, err
	}
	ttl, err := cluster.WorkflowTTL()
	if err != nil {
		return nil, err
	}

	spec := map[string]any{
		"entrypoint": "main",
		"templates": []any{
			map[string]any{
				"name": "main",
				"container": map[string]any{
					"name":    "main",
					"image":   image,
					"command": []any{"octoba", "publish-message"},
					"env":     publishEnvironment(args.Subject, cluster, data),
					"volumeMounts": []any{
						map[string]any{
							"name":      "nats",
							"mountPath": natsMountPath,
							"readOnly":  true,
						},
					},
				},
				"volumes": []any{
					map[string]any{
						"name": "nats",
						"secret": map[string]any{
							"secretName": apply.NATSSecretName,
						},
					},
				},
			},
		},
	}
	if ttl > 0 {
		spec["ttlStrategy"] = map[string]any{
			"secondsAfterCompletion": int64(ttl / time.Second),
		}
	}

	return &unstructured.Unstructured{Object: map[string]any{
		"apiVersion": WorkflowAPIVersion,
		"kind":       WorkflowKind,
		"metadata": map[string]any{
			"generateName": WorkflowGenerateName,
			"namespace":    args.Namespace,
		},
		"spec": spec,
	}}, nil
}
