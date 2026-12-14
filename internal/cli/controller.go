package cli

import (
	"context"
	"log"
	"os"
	"os/signal"
	"syscall"

	"github.com/zon/octoba/internal/controller"
)

// ControllerCmd runs the cluster-wide controller service.
type ControllerCmd struct{}

func (*ControllerCmd) Run(app *App) error {
	namespace, err := controller.NamespaceFromEnvironment(os.Getenv)
	if err != nil {
		return err
	}

	client, err := kubernetesClient(app.Context)
	if err != nil {
		return err
	}
	dynamicClient, err := kubernetesDynamicClient(app.Context)
	if err != nil {
		return err
	}

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	return (&controller.Controller{
		Kubernetes: client,
		Dynamic:    dynamicClient,
		Namespace:  namespace,
		Logger:     log.New(os.Stderr, "", 0),
	}).Run(ctx)
}
