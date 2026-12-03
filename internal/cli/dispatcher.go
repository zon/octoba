package cli

import (
	"context"
	"fmt"
	"os"

	"github.com/zon/octoba/internal/dispatcher"
	"k8s.io/client-go/dynamic"
	"k8s.io/client-go/kubernetes"
	"k8s.io/client-go/rest"
)

// DispatcherCmd runs the cluster-wide dispatcher service.
type DispatcherCmd struct{}

func (*DispatcherCmd) Run() error {
	settings, err := dispatcher.LoadSettings(os.Getenv)
	if err != nil {
		return err
	}

	credentials, err := dispatcher.LoadCredentials(dispatcher.CredentialDir, settings.Auth, settings.TLS)
	if err != nil {
		return err
	}

	client, err := dispatcher.Connect(settings, credentials)
	if err != nil {
		return err
	}
	defer client.Close()

	kubernetesClient, err := dispatcherKubernetesClient()
	if err != nil {
		return err
	}

	dynamicClient, err := dispatcherDynamicClient()
	if err != nil {
		return err
	}

	configMaps := dispatcher.NewKubernetesClient(kubernetesClient.CoreV1().ConfigMaps(settings.Namespace))
	payloadLimit := settings.PayloadLimit
	if payloadLimit <= 0 {
		payloadLimit = client.MaxPayload()
	}
	deadLetters := &dispatcher.NATSDeadLetterPublisher{
		Publisher:    client.Publisher,
		PayloadLimit: payloadLimit,
	}
	reconciler := &dispatcher.Reconciler{
		Kubernetes:  configMaps,
		States:      configMaps,
		Stream:      client.JetStream,
		Workflows:   dispatcher.NewWorkflowClient(dynamicClient),
		DeadLetters: deadLetters,
		Clock:       dispatcher.SystemClock{},
		Namespace:   settings.Namespace,
		StreamName:  settings.Stream,
		Settings:    settings,
		Reconnect:   client.Reconnected,
	}
	return reconciler.Run(context.Background())
}

func dispatcherKubernetesClient() (kubernetes.Interface, error) {
	config, err := dispatcherRestConfig()
	if err != nil {
		return nil, err
	}

	client, err := kubernetes.NewForConfig(config)
	if err != nil {
		return nil, fmt.Errorf("create Kubernetes client: %w", err)
	}
	return client, nil
}

func dispatcherDynamicClient() (dynamic.Interface, error) {
	config, err := dispatcherRestConfig()
	if err != nil {
		return nil, err
	}

	client, err := dynamic.NewForConfig(config)
	if err != nil {
		return nil, fmt.Errorf("create Kubernetes dynamic client: %w", err)
	}
	return client, nil
}

func dispatcherRestConfig() (*rest.Config, error) {
	config, err := rest.InClusterConfig()
	if err != nil {
		config, err = kubernetesConfig("")
		if err != nil {
			return nil, fmt.Errorf("load Kubernetes config: %w", err)
		}
	}
	return config, nil
}
