package rulesequence

import (
	"context"
	"fmt"
	"slices"

	"github.com/grafana/grafana-app-sdk/operator"
	"github.com/grafana/grafana-app-sdk/resource"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
)

// legacyFinalizers were added by the opinionated watcher that used to maintain
// an in-memory membership index. Nothing removes them anymore, so a sequence
// still carrying one would stay in Terminating forever once deleted.
var legacyFinalizers = []string{
	"alerting.rules-rulesequences-finalizer",
	"alerting.rules-wip",
}

type patcher interface {
	PatchInto(ctx context.Context, identifier resource.Identifier, patch resource.PatchRequest, options resource.PatchOptions, into resource.Object) error
}

// FinalizerCleanup strips legacy finalizers from RuleSequences. It must run as
// a plain watcher: the opinionated wrapper would add a finalizer of its own.
// The informer's initial list delivers every existing sequence as an Add, so
// each is cleaned once on startup, including ones already being deleted.
type FinalizerCleanup struct {
	client patcher
}

var _ operator.ResourceWatcher = (*FinalizerCleanup)(nil)

func NewFinalizerCleanup(client patcher) *FinalizerCleanup {
	return &FinalizerCleanup{client: client}
}

func (c *FinalizerCleanup) Add(ctx context.Context, obj resource.Object) error {
	return c.removeLegacyFinalizers(ctx, obj)
}

func (c *FinalizerCleanup) Update(ctx context.Context, _, obj resource.Object) error {
	return c.removeLegacyFinalizers(ctx, obj)
}

func (c *FinalizerCleanup) Delete(context.Context, resource.Object) error {
	return nil
}

func (c *FinalizerCleanup) removeLegacyFinalizers(ctx context.Context, obj resource.Object) error {
	finalizers := obj.GetFinalizers()
	kept := slices.DeleteFunc(slices.Clone(finalizers), func(f string) bool {
		return slices.Contains(legacyFinalizers, f)
	})
	if len(kept) == len(finalizers) {
		return nil
	}
	patch := resource.PatchRequest{Operations: []resource.PatchOperation{
		// Pinning the resource version makes a concurrent change fail with a
		// conflict, which the informer retries with the newer object.
		{Operation: resource.PatchOpReplace, Path: "/metadata/resourceVersion", Value: obj.GetResourceVersion()},
		{Operation: resource.PatchOpReplace, Path: "/metadata/finalizers", Value: kept},
	}}
	err := c.client.PatchInto(ctx, obj.GetStaticMetadata().Identifier(), patch, resource.PatchOptions{}, obj)
	if err != nil && !apierrors.IsNotFound(err) {
		return fmt.Errorf("removing legacy finalizers from rule sequence %q: %w", obj.GetName(), err)
	}
	return nil
}
