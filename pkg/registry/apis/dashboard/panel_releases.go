package dashboard

import (
	"context"
	"encoding/json"
	"fmt"
	"math"
	"net/http"
	"strconv"
	"time"

	"github.com/google/uuid"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/apimachinery/pkg/runtime/schema"
	"k8s.io/apiserver/pkg/admission"
	"k8s.io/client-go/discovery"

	dashv0 "github.com/grafana/grafana/apps/dashboard/pkg/apis/dashboard/v0alpha1"
	dashv1 "github.com/grafana/grafana/apps/dashboard/pkg/apis/dashboard/v1"
	dashv2 "github.com/grafana/grafana/apps/dashboard/pkg/apis/dashboard/v2"
	dashv2alpha1 "github.com/grafana/grafana/apps/dashboard/pkg/apis/dashboard/v2alpha1"
	dashv2beta1 "github.com/grafana/grafana/apps/dashboard/pkg/apis/dashboard/v2beta1"
	"github.com/grafana/grafana/pkg/apimachinery/utils"
	"github.com/grafana/grafana/pkg/services/apiserver"
)

const panelReleaseSaveHeader = "X-Grafana-Panel-Release-Save"
const assistantPanelPlugin = "grafana-assistant-panel"

type panelReleasePin struct {
	panel   int64
	release uuid.UUID
}

type panelPins map[panelReleasePin]struct{}

func (pins panelPins) add(plugin string, id float64, options map[string]any) error {
	if plugin != assistantPanelPlugin || options["mode"] != "custom-release" {
		return nil
	}
	ref, _ := options["visualRelease"].(map[string]any)
	if page, _ := ref["pageId"].(string); page != "" {
		return nil
	}
	raw, _ := ref["releaseId"].(string)
	release, err := uuid.Parse(raw)
	// Only native draft IDs (UUIDv8) require admission. Older releases were durable at stage time.
	if err != nil || release.Version() != 8 {
		return nil
	}
	if id < 1 || id > 1<<53-1 || math.Trunc(id) != id {
		return apierrors.NewBadRequest("dashboard release requires a positive integer panel ID")
	}
	pins[panelReleasePin{int64(id), release}] = struct{}{}
	return nil
}

func (pins panelPins) classic(spec map[string]any) error {
	panels, _ := spec["panels"].([]any)
	for _, item := range panels {
		panel, _ := item.(map[string]any)
		plugin, _ := panel["type"].(string)
		options, _ := panel["options"].(map[string]any)
		var id float64
		switch n := panel["id"].(type) {
		case float64:
			id = n
		case int64:
			id = float64(n)
		case int:
			id = float64(n)
		case json.Number:
			id, _ = n.Float64()
		}
		if err := pins.add(plugin, id, options); err != nil {
			return err
		}
		if err := pins.classic(panel); err != nil {
			return err
		}
	}
	return nil
}

func dashboardPanelPins(obj runtime.Object) (panelPins, error) {
	pins := panelPins{}
	switch d := obj.(type) {
	case nil:
	case *dashv0.Dashboard:
		return pins, pins.classic(d.Spec.Object)
	case *dashv1.Dashboard:
		return pins, pins.classic(d.Spec.Object)
	case *dashv2alpha1.Dashboard:
		for _, e := range d.Spec.Elements {
			if p := e.PanelKind; p != nil {
				v := p.Spec.VizConfig
				if err := pins.add(v.Kind, p.Spec.Id, v.Spec.Options); err != nil {
					return nil, err
				}
			}
		}
	case *dashv2beta1.Dashboard:
		for _, e := range d.Spec.Elements {
			if p := e.PanelKind; p != nil {
				v := p.Spec.VizConfig
				if err := pins.add(v.Group, p.Spec.Id, v.Spec.Options); err != nil {
					return nil, err
				}
			}
		}
	case *dashv2.Dashboard:
		for _, e := range d.Spec.Elements {
			if p := e.PanelKind; p != nil {
				v := p.Spec.VizConfig
				if err := pins.add(v.Group, p.Spec.Id, v.Spec.Options); err != nil {
					return nil, err
				}
			}
		}
	default:
		return nil, fmt.Errorf("unsupported dashboard version: %T", obj)
	}
	return pins, nil
}

func (b *DashboardsAPIBuilder) preparePanelReleases(ctx context.Context, a admission.Attributes) error {
	pins, err := dashboardPanelPins(a.GetObject())
	if err != nil || len(pins) == 0 {
		return err
	}
	old, err := dashboardPanelPins(a.GetOldObject())
	if err != nil {
		return err
	}
	for ref := range old {
		delete(pins, ref)
	}
	if len(pins) == 0 {
		return nil
	}
	if a.GetOperation() == admission.Create {
		return apierrors.NewBadRequest("save the new dashboard before attaching a dashboard-owned panel release")
	}
	if b.panelReleaseWriter == nil {
		return apierrors.NewServiceUnavailable("dashboard panel release preparation is unavailable")
	}
	owner, err := utils.MetaAccessor(a.GetOldObject())
	if err != nil {
		return err
	}
	if owner.GetUID() == "" || owner.GetName() != a.GetName() || owner.GetNamespace() != a.GetNamespace() {
		return apierrors.NewBadRequest("missing dashboard release owner")
	}
	// Bound the whole admission, including dashboards that change multiple drawings.
	ctx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	return b.panelReleaseWriter(ctx, a.GetNamespace(), a.GetName(), string(owner.GetUID()), pins, a.IsDryRun())
}

type panelReleaseWriter func(context.Context, string, string, string, panelPins, bool) error

func newPanelReleaseWriter(provider apiserver.RestConfigProvider) panelReleaseWriter {
	return func(ctx context.Context, ns, name, owner string, pins panelPins, dryRun bool) error {
		cfg, err := provider.GetRestConfig(ctx)
		if err != nil {
			return err
		}
		client, err := discovery.NewDiscoveryClientForConfig(cfg)
		if err != nil {
			return err
		}
		for pin := range pins {
			// The in-process app resource route applies plugin access checks and passes the
			// authenticated requester's identity to Assistant. The destination is fixed.
			path := []string{"apis", "grafana-assistant-app", "v0alpha1", "namespaces", ns, "app", "instance", "resources", "api", "v1", "dashboard-panels", name, strconv.FormatInt(pin.panel, 10), "releases", pin.release.String(), "prepare-save"}
			result := client.RESTClient().Post().AbsPath(path...).
				Param("ownerUid", owner).Param("checkOnly", strconv.FormatBool(dryRun)).
				SetHeader("Content-Type", "application/json").Body([]byte("{}")).Do(ctx)
			var status int
			raw, err := result.StatusCode(&status).Raw()
			if err != nil {
				switch status {
				case http.StatusConflict, http.StatusNotFound:
					return apierrors.NewConflict(schema.GroupResource{Group: "dashboard.grafana.app", Resource: "dashboards"}, name, fmt.Errorf("panel %d release is unavailable for this dashboard", pin.panel))
				case http.StatusForbidden, http.StatusUnauthorized:
					return apierrors.NewForbidden(schema.GroupResource{Group: "dashboard.grafana.app", Resource: "dashboards"}, name, fmt.Errorf("cannot prepare panel %d with this identity", pin.panel))
				default:
					return apierrors.NewServiceUnavailable(fmt.Sprintf("could not prepare release for panel %d: %v", pin.panel, err))
				}
			}
			var response struct {
				Data struct {
					ReleaseID uuid.UUID `json:"releaseId"`
				} `json:"data"`
			}
			if json.Unmarshal(raw, &response) != nil || response.Data.ReleaseID != pin.release {
				return fmt.Errorf("invalid release acknowledgement for panel %d", pin.panel)
			}
		}
		return nil
	}
}
