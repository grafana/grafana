package cascadedelete

import (
	"context"
	"errors"
	"fmt"
	"net/http"

	"k8s.io/client-go/rest"

	dashv0 "github.com/grafana/grafana/apps/dashboard/pkg/apis/dashboard/v0alpha1"
	folders "github.com/grafana/grafana/apps/folder/pkg/apis/folder/v1"
)

// WithPanelOwner delegates only the selected tenant's cleanup to its embedded dashboard API.
func WithPanelOwner(namespace string, owner rest.Interface) ControllerOption {
	return func(c *Controller) {
		c.reconciler.cleanupPanels = func(ctx context.Context, f *folders.Folder) error {
			if f.Namespace != namespace {
				return nil
			}
			if f.UID == "" {
				return errors.New("missing terminating folder UID")
			}
			var code int
			err := owner.Post().AbsPath("apis", dashv0.GROUP, dashv0.VERSION, "namespaces", namespace, "folderpanelcleanups").
				Param("folder", f.Name).Param("uid", string(f.UID)).Do(ctx).StatusCode(&code).Error()
			if err != nil {
				return err
			}
			if code != http.StatusNoContent {
				return fmt.Errorf("panel owner returned unexpected status %d", code)
			}
			return nil
		}
	}
}
