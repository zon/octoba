package controller

import (
	"context"
	"fmt"

	"github.com/zon/octoba/internal/apply"
	"github.com/zon/octoba/internal/bootstrap"
	"github.com/zon/octoba/internal/webhooks"
	corev1 "k8s.io/api/core/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/client-go/informers"
	typedcoordv1 "k8s.io/client-go/kubernetes/typed/coordination/v1"
	"k8s.io/client-go/tools/cache"
)

// ReconcileWebhookSubjects adds the subjects in the webhooks ConfigMap to the
// stream under the stream lease.
func ReconcileWebhookSubjects(
	ctx context.Context,
	stream apply.StreamClient,
	leases typedcoordv1.LeaseInterface,
	namespace string,
	streamName string,
	configMap *corev1.ConfigMap,
	options apply.StreamLeaseOptions,
) error {
	if configMap == nil {
		return nil
	}

	config, err := webhooks.LoadConfigMap(configMap)
	if err != nil {
		return err
	}
	if _, err := apply.AddStreamSubjects(
		ctx,
		stream,
		leases,
		namespace,
		streamName,
		config.StreamSubjects(),
		options,
	); err != nil {
		return fmt.Errorf("add webhook subjects to stream %q: %w", streamName, err)
	}
	return nil
}

func (c *Controller) reconcileWebhooks(
	ctx context.Context,
	cluster *apply.ClusterConfig,
	stream apply.StreamClient,
) error {
	configMap, err := c.Kubernetes.CoreV1().ConfigMaps(c.Namespace).Get(
		ctx,
		webhooks.ConfigMapName,
		metav1.GetOptions{},
	)
	if apierrors.IsNotFound(err) {
		return nil
	}
	if err != nil {
		return fmt.Errorf(
			"get webhooks ConfigMap %q in namespace %q: %w",
			webhooks.ConfigMapName,
			c.Namespace,
			err,
		)
	}

	leases := c.Leases
	if leases == nil {
		leases = c.Kubernetes.CoordinationV1().Leases(c.Namespace)
	}
	return ReconcileWebhookSubjects(
		ctx,
		stream,
		leases,
		c.Namespace,
		cluster.NATS.Stream,
		configMap,
		c.LeaseOptions,
	)
}

func (c *Controller) watchConfigMaps(ctx context.Context, events chan<- *corev1.ConfigMap) error {
	factory := informers.NewSharedInformerFactoryWithOptions(
		c.Kubernetes,
		c.resyncPeriod(),
		informers.WithNamespace(c.Namespace),
	)
	informer := factory.Core().V1().ConfigMaps().Informer()
	_, err := informer.AddEventHandler(cache.ResourceEventHandlerFuncs{
		AddFunc: func(object interface{}) {
			enqueueConfigMap(ctx, events, object)
		},
		UpdateFunc: func(_, object interface{}) {
			enqueueConfigMap(ctx, events, object)
		},
	})
	if err != nil {
		return fmt.Errorf("watch controller ConfigMaps in namespace %q: %w", c.Namespace, err)
	}

	factory.Start(ctx.Done())
	if !cache.WaitForCacheSync(ctx.Done(), informer.HasSynced) {
		if err := ctx.Err(); err != nil {
			return err
		}
		return fmt.Errorf("sync ConfigMap informer in namespace %q", c.Namespace)
	}
	return nil
}

func enqueueConfigMap(ctx context.Context, events chan<- *corev1.ConfigMap, object interface{}) {
	configMap, ok := object.(*corev1.ConfigMap)
	if !ok {
		return
	}
	switch configMap.Name {
	case bootstrap.ConfigMapName, webhooks.ConfigMapName:
		select {
		case events <- configMap:
		case <-ctx.Done():
		}
	}
}
