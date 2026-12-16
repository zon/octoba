package controller

import (
	"context"

	"github.com/zon/octoba/internal/apply"
)

const (
	// Finalizer keeps an OctobaConfig until the controller deletes its consumer.
	Finalizer = apply.OctobaConfigFinalizer
	// FinalizerName is an alias for Finalizer.
	FinalizerName = Finalizer
	// OctobaConfigFinalizer is an alias for Finalizer.
	OctobaConfigFinalizer = Finalizer
)

type finalizerActions struct {
	add    func(context.Context, *apply.OctobaConfig, string) error
	remove func(context.Context, *apply.OctobaConfig, string) error
}

type configFinalizerStore interface {
	AddFinalizer(context.Context, *apply.OctobaConfig, string) error
	RemoveFinalizer(context.Context, *apply.OctobaConfig, string) error
}

type namedFinalizerStore interface {
	AddFinalizer(context.Context, string, string, string) error
	RemoveFinalizer(context.Context, string, string, string) error
}

type configFinalizerWithoutName interface {
	AddFinalizer(context.Context, *apply.OctobaConfig) error
	RemoveFinalizer(context.Context, *apply.OctobaConfig) error
}

type namedFinalizerWithoutName interface {
	AddFinalizer(context.Context, string, string) error
	RemoveFinalizer(context.Context, string, string) error
}

func (r *Reconciler) ensureFinalizer(ctx context.Context, cfg *apply.OctobaConfig) error {
	if apply.HasFinalizer(cfg, Finalizer) {
		return nil
	}

	actions := r.finalizerActions()
	if actions == nil {
		addFinalizerInMemory(cfg, Finalizer)
		return nil
	}
	if err := actions.add(ctx, cfg, Finalizer); err != nil {
		return err
	}
	addFinalizerInMemory(cfg, Finalizer)
	return nil
}

func (r *Reconciler) finalize(ctx context.Context, cfg *apply.OctobaConfig) error {
	if err := r.removeRoute(ctx, cfg); err != nil {
		return err
	}
	if !apply.HasFinalizer(cfg, Finalizer) {
		return nil
	}
	stream := ""
	if r.Cluster != nil {
		stream = r.Cluster.NATS.Stream
	}
	for _, name := range finalizerConsumers(cfg) {
		if err := r.deleteConsumer(stream, name); err != nil {
			return err
		}
	}

	if actions := r.finalizerActions(); actions != nil {
		if err := actions.remove(ctx, cfg, Finalizer); err != nil {
			return err
		}
	}
	removeFinalizerInMemory(cfg, Finalizer)
	return nil
}

func (r *Reconciler) finalizerActions() *finalizerActions {
	for _, candidate := range []any{r.Configs, r.ConfigStore, r.Finalizers, r.Finalizer} {
		if actions := finalizerActionsFor(candidate); actions != nil {
			return actions
		}
	}
	if actions := finalizerActionsFor(r.Resources); actions != nil {
		return actions
	}
	if r.Dynamic != nil {
		return finalizerActionsFor(apply.NewOctobaConfigStore(r.Dynamic))
	}
	return nil
}

func finalizerActionsFor(value any) *finalizerActions {
	switch store := value.(type) {
	case configFinalizerStore:
		return &finalizerActions{add: store.AddFinalizer, remove: store.RemoveFinalizer}
	case namedFinalizerStore:
		return &finalizerActions{
			add: func(ctx context.Context, cfg *apply.OctobaConfig, finalizer string) error {
				return store.AddFinalizer(ctx, cfg.Namespace, cfg.Name, finalizer)
			},
			remove: func(ctx context.Context, cfg *apply.OctobaConfig, finalizer string) error {
				return store.RemoveFinalizer(ctx, cfg.Namespace, cfg.Name, finalizer)
			},
		}
	case configFinalizerWithoutName:
		return &finalizerActions{
			add: func(ctx context.Context, cfg *apply.OctobaConfig, _ string) error {
				return store.AddFinalizer(ctx, cfg)
			},
			remove: func(ctx context.Context, cfg *apply.OctobaConfig, _ string) error {
				return store.RemoveFinalizer(ctx, cfg)
			},
		}
	case namedFinalizerWithoutName:
		return &finalizerActions{
			add: func(ctx context.Context, cfg *apply.OctobaConfig, _ string) error {
				return store.AddFinalizer(ctx, cfg.Namespace, cfg.Name)
			},
			remove: func(ctx context.Context, cfg *apply.OctobaConfig, _ string) error {
				return store.RemoveFinalizer(ctx, cfg.Namespace, cfg.Name)
			},
		}
	default:
		return nil
	}
}

func finalizerConsumers(cfg *apply.OctobaConfig) []string {
	names := make([]string, 0, 2)
	if cfg.Status.Consumer != "" {
		names = append(names, cfg.Status.Consumer)
	}
	if name := ConsumerName(cfg); name != "" && name != cfg.Status.Consumer {
		names = append(names, name)
	}
	return names
}

func addFinalizerInMemory(cfg *apply.OctobaConfig, finalizer string) {
	if cfg == nil || apply.HasFinalizer(cfg, finalizer) {
		return
	}
	cfg.Finalizers = append(cfg.Finalizers, finalizer)
}

func removeFinalizerInMemory(cfg *apply.OctobaConfig, finalizer string) {
	if cfg == nil {
		return
	}
	kept := make([]string, 0, len(cfg.Finalizers))
	for _, candidate := range cfg.Finalizers {
		if candidate == finalizer {
			continue
		}
		kept = append(kept, candidate)
	}
	if len(kept) == 0 {
		cfg.Finalizers = nil
		return
	}
	cfg.Finalizers = kept
}
