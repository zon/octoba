package controller

import (
	"context"
	"fmt"
	"strings"

	"github.com/zon/octoba/internal/apply"
	"github.com/zon/octoba/internal/bootstrap"
	"github.com/zon/octoba/internal/config"
	"github.com/zon/octoba/internal/webhooks"
	corev1 "k8s.io/api/core/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/client-go/informers"
	"k8s.io/client-go/kubernetes"
	typedcorev1 "k8s.io/client-go/kubernetes/typed/core/v1"
	"k8s.io/client-go/tools/cache"
)

func (r *Reconciler) reconcileRoutes(ctx context.Context, cfg *apply.OctobaConfig) error {
	if r == nil || cfg == nil || r.routeClient() == nil {
		return nil
	}
	return r.syncRoute(ctx, cfg, routeWebhooks(cfg.Spec.Webhooks))
}

func (r *Reconciler) removeRoute(ctx context.Context, cfg *apply.OctobaConfig) error {
	if r == nil || cfg == nil || r.routeClient() == nil {
		return nil
	}
	return r.syncRoute(ctx, cfg, nil)
}

func (r *Reconciler) routeClient() kubernetes.Interface {
	if r.Kubernetes != nil {
		return r.Kubernetes
	}
	if store, ok := r.Resources.(*apply.KubernetesResourceStore); ok {
		return store.Client
	}
	return nil
}

func (r *Reconciler) syncRoute(
	ctx context.Context,
	cfg *apply.OctobaConfig,
	desired []webhooks.RouteWebhook,
) error {
	annotation := strings.TrimSpace(repositoryAnnotation(cfg))
	if annotation == "" {
		if len(desired) == 0 {
			return nil
		}
		return conditionError(ReasonInvalid, "metadata.annotations[%s]: required", apply.RepositoryAnnotation)
	}
	uri, err := webhooks.NormalizeURI(annotation)
	if err != nil {
		return conditionError(ReasonInvalid, "metadata.annotations[%s]: %v", apply.RepositoryAnnotation, err)
	}

	namespace := r.routeNamespace(cfg)
	configMaps := r.routeClient().CoreV1().ConfigMaps(namespace)
	current, err := configMaps.Get(ctx, webhooks.RoutesConfigMapName, metav1.GetOptions{})
	if apierrors.IsNotFound(err) {
		if len(desired) == 0 {
			return nil
		}
		return r.createRoutesConfigMap(ctx, configMaps, namespace, uri, nil, desired)
	}
	if err != nil {
		return fmt.Errorf(
			"get webhook routes ConfigMap %q in namespace %q: %w",
			webhooks.RoutesConfigMapName,
			namespace,
			err,
		)
	}

	var routes []webhooks.Route
	if data, ok := current.Data[webhooks.RoutesConfigMapKey]; ok && strings.TrimSpace(data) != "" {
		routes, err = webhooks.ParseRoutes([]byte(data))
		if err != nil {
			return fmt.Errorf(
				"parse webhook routes ConfigMap %q in namespace %q: %w",
				webhooks.RoutesConfigMapName,
				namespace,
				err,
			)
		}
	}

	updated := replaceRoute(routes, uri, desired)
	encoded, err := webhooks.MarshalRoutes(updated)
	if err != nil {
		return fmt.Errorf("encode webhook routes: %w", err)
	}
	if existing, ok := current.Data[webhooks.RoutesConfigMapKey]; ok && existing == string(encoded) {
		return nil
	}

	configMap := current.DeepCopy()
	if configMap.Data == nil {
		configMap.Data = make(map[string]string)
	}
	configMap.Data[webhooks.RoutesConfigMapKey] = string(encoded)
	if _, err := configMaps.Update(ctx, configMap, metav1.UpdateOptions{}); err != nil {
		return fmt.Errorf(
			"update webhook routes ConfigMap %q in namespace %q: %w",
			webhooks.RoutesConfigMapName,
			namespace,
			err,
		)
	}
	return nil
}

func (r *Reconciler) createRoutesConfigMap(
	ctx context.Context,
	configMaps typedcorev1.ConfigMapInterface,
	namespace string,
	uri string,
	existing []webhooks.Route,
	desired []webhooks.RouteWebhook,
) error {
	encoded, err := webhooks.MarshalRoutes(replaceRoute(existing, uri, desired))
	if err != nil {
		return fmt.Errorf("encode webhook routes: %w", err)
	}
	configMap := &corev1.ConfigMap{
		ObjectMeta: metav1.ObjectMeta{
			Name:      webhooks.RoutesConfigMapName,
			Namespace: namespace,
		},
		Data: map[string]string{webhooks.RoutesConfigMapKey: string(encoded)},
	}
	if _, err := configMaps.Create(ctx, configMap, metav1.CreateOptions{}); err != nil {
		return fmt.Errorf(
			"create webhook routes ConfigMap %q in namespace %q: %w",
			webhooks.RoutesConfigMapName,
			namespace,
			err,
		)
	}
	return nil
}

func (r *Reconciler) routeNamespace(cfg *apply.OctobaConfig) string {
	if namespace := strings.TrimSpace(cfg.Spec.OctobaNamespace); namespace != "" {
		return namespace
	}
	return r.Namespace
}

func replaceRoute(routes []webhooks.Route, uri string, desired []webhooks.RouteWebhook) []webhooks.Route {
	updated := make([]webhooks.Route, 0, len(routes)+1)
	replaced := false
	for _, route := range routes {
		if route.URI != uri {
			updated = append(updated, route)
			continue
		}
		if replaced {
			continue
		}
		replaced = true
		if len(desired) != 0 {
			route.Webhooks = desired
			updated = append(updated, route)
		}
	}
	if !replaced && len(desired) != 0 {
		updated = append(updated, webhooks.Route{URI: uri, Webhooks: desired})
	}
	return updated
}

func routeWebhooks(configWebhooks []apply.OctobaWebhook) []webhooks.RouteWebhook {
	if len(configWebhooks) == 0 {
		return nil
	}
	converted := make([]webhooks.RouteWebhook, 0, len(configWebhooks))
	for _, webhook := range configWebhooks {
		converted = append(converted, webhooks.RouteWebhook{
			Subject: webhook.Subject,
			Events:  append([]string(nil), webhook.Events...),
			Filters: routeFilters(webhook.Filters),
		})
	}
	return converted
}

func routeFilters(filters config.Filters) webhooks.Filters {
	return webhooks.Filters{
		Require: routeFilterEntries(filters.Require),
		Reject:  routeFilterEntries(filters.Reject),
	}
}

func routeFilterEntries(entries []config.Filter) []webhooks.Filter {
	if entries == nil {
		return nil
	}
	converted := make([]webhooks.Filter, 0, len(entries))
	for _, entry := range entries {
		converted = append(converted, webhooks.Filter{
			Path:   entry.Path,
			Values: append([]string(nil), entry.Values...),
		})
	}
	return converted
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
	if configMap.Name != bootstrap.ConfigMapName {
		return
	}
	select {
	case events <- configMap:
	case <-ctx.Done():
	}
}
