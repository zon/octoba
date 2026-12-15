package publish

import (
	"context"
	"fmt"
	"time"

	"github.com/zon/octoba/internal/apply"
	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/runtime/schema"
	"k8s.io/client-go/kubernetes"
)

const (
	// WorkflowAPIVersion is the Argo Workflows API version.
	WorkflowAPIVersion = "argoproj.io/v1alpha1"
	// WorkflowKind is the Argo Workflows Workflow kind.
	WorkflowKind = "Workflow"
	// WorkflowGenerateName prefixes each publish Workflow name.
	WorkflowGenerateName = "octoba-publish-"
	// PayloadKey is the publish payload Secret key and mounted file name.
	PayloadKey = "payload"
	// PayloadFile is the mounted payload file path in the publish container.
	PayloadFile = payloadMountPath + "/" + PayloadKey
	// PayloadFileEnv names the environment variable holding PayloadFile.
	PayloadFileEnv = "OCTOBA_PUBLISH_PAYLOAD_FILE"

	payloadSecretGenerateName = "octoba-publish-payload-"
	payloadVolumeName         = "payload"
	payloadMountPath          = "/etc/octoba/publish"
	natsMountPath             = "/etc/octoba/nats"
)

var workflowResource = schema.GroupVersionResource{
	Group:    "argoproj.io",
	Version:  "v1alpha1",
	Resource: "workflows",
}

func createPayloadSecret(
	ctx context.Context,
	client kubernetes.Interface,
	namespace string,
	data []byte,
) (*corev1.Secret, error) {
	secret := &corev1.Secret{
		ObjectMeta: metav1.ObjectMeta{
			GenerateName: payloadSecretGenerateName,
			Namespace:    namespace,
		},
		Data: map[string][]byte{PayloadKey: data},
	}
	created, err := client.CoreV1().Secrets(namespace).Create(ctx, secret, metav1.CreateOptions{})
	if err != nil {
		return nil, fmt.Errorf("create publish payload Secret in namespace %q: %w", namespace, err)
	}
	return created, nil
}

func deletePayloadSecret(ctx context.Context, client kubernetes.Interface, secret *corev1.Secret) {
	_ = client.CoreV1().Secrets(secret.Namespace).Delete(ctx, secret.Name, metav1.DeleteOptions{})
}

func ownPayloadSecret(
	ctx context.Context,
	client kubernetes.Interface,
	secret *corev1.Secret,
	workflow *unstructured.Unstructured,
) error {
	secret.OwnerReferences = append(secret.OwnerReferences, metav1.OwnerReference{
		APIVersion: workflow.GetAPIVersion(),
		Kind:       workflow.GetKind(),
		Name:       workflow.GetName(),
		UID:        workflow.GetUID(),
	})
	if _, err := client.CoreV1().Secrets(secret.Namespace).Update(ctx, secret, metav1.UpdateOptions{}); err != nil {
		return fmt.Errorf(
			"set publish payload Secret %q owner to Workflow %q: %w",
			secret.Name,
			workflow.GetName(),
			err,
		)
	}
	return nil
}

func renderWorkflow(
	args Args,
	match matchedTrigger,
	cluster *apply.ClusterConfig,
	payloadSecretName string,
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
					"args":    []any{args.Subject},
					"env":     publishEnvironment(cluster),
					"volumeMounts": []any{
						map[string]any{
							"name":      "nats",
							"mountPath": natsMountPath,
							"readOnly":  true,
						},
						map[string]any{
							"name":      payloadVolumeName,
							"mountPath": payloadMountPath,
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
					map[string]any{
						"name": payloadVolumeName,
						"secret": map[string]any{
							"secretName": payloadSecretName,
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
