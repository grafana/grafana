package cascadedelete

import (
	"context"
	"errors"
	"fmt"
	"time"

	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/client-go/dynamic"

	dashv0 "github.com/grafana/grafana/apps/dashboard/pkg/apis/dashboard/v0alpha1"
)

// WithPanelGuard checks the owning store before releasing the folder. The folder API, not
// the controller, has the tenant's migration state and storage configuration.
func WithPanelGuard(folders dynamic.Interface, timeout time.Duration) ControllerOption {
	return func(c *Controller) { c.reconciler.panelGuard = &panelGuard{folders, timeout} }
}

type panelGuard struct {
	folders dynamic.Interface
	timeout time.Duration
}

func (g *panelGuard) check(ctx context.Context, namespace, folder string) error {
	if g.timeout > 0 {
		var cancel context.CancelFunc
		ctx, cancel = context.WithTimeout(ctx, g.timeout)
		defer cancel()
	}
	obj, err := g.folders.Resource(folderGVR).Namespace(namespace).Get(ctx, folder, metav1.GetOptions{}, "librarypanelcount")
	if err != nil {
		return fmt.Errorf("verify library panel count: %w", err)
	}
	stats, _, err := unstructured.NestedSlice(obj.Object, "counts")
	if err != nil || len(stats) != 1 {
		return errors.New("expected one authoritative library panel count")
	}
	stat, ok := stats[0].(map[string]any)
	if !ok || stat["group"] != dashv0.GROUP || stat["resource"] != dashv0.LIBRARY_PANEL_RESOURCE {
		return errors.New("expected a library panel count")
	}
	n, ok := stat["count"].(int64)
	if !ok || n < 0 {
		return errors.New("invalid library panel count")
	}
	if n != 0 {
		return fmt.Errorf("library panels remaining in folder: %d", n)
	}
	return nil
}
