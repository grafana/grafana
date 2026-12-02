package cascadedelete

import (
	"context"
	"errors"
	"fmt"
	"time"

	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/util/sets"
	"k8s.io/client-go/dynamic"
)

// WithLegacyPanelGuard requires an authoritative SQL panel count before releasing a folder
// in the selected namespaces. It is for stacks where library panels are still legacy-owned.
func WithLegacyPanelGuard(folders dynamic.Interface, namespaces sets.Set[string], timeout time.Duration) ControllerOption {
	return func(c *Controller) {
		c.reconciler.panelGuard = &legacyPanelGuard{folders, namespaces, timeout}
	}
}

type legacyPanelGuard struct {
	folders    dynamic.Interface
	namespaces sets.Set[string]
	timeout    time.Duration
}

func (g *legacyPanelGuard) check(ctx context.Context, namespace, folder string) error {
	if !g.namespaces.Has(namespace) {
		return nil
	}
	if g.timeout > 0 {
		var cancel context.CancelFunc
		ctx, cancel = context.WithTimeout(ctx, g.timeout)
		defer cancel()
	}
	obj, err := g.folders.Resource(folderGVR).Namespace(namespace).Get(ctx, folder, metav1.GetOptions{}, "counts")
	if err != nil {
		return fmt.Errorf("verify legacy library elements: %w", err)
	}
	stats, _, err := unstructured.NestedSlice(obj.Object, "counts")
	if err != nil {
		return err
	}
	// The unified index can miss a legacy-only panel or retain a stale copy. Only a
	// single, explicit zero from sql-fallback establishes emptiness for this guard.
	seen := false
	for _, entry := range stats {
		stat, ok := entry.(map[string]any)
		if !ok || stat["group"] != "sql-fallback" || stat["resource"] != "library_elements" {
			continue
		}
		n, ok := stat["count"].(int64)
		if !ok || n < 0 || seen {
			return errors.New("invalid legacy library element count")
		}
		if n > 0 {
			return fmt.Errorf("folder still contains %d legacy library elements", n)
		}
		seen = true
	}
	if !seen {
		return errors.New("folder counts did not report authoritative legacy library elements")
	}
	return nil
}
