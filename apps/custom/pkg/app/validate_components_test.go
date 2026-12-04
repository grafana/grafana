package app

import (
	"testing"

	"github.com/grafana/grafana-app-sdk/app"
	"github.com/grafana/grafana-app-sdk/resource"
	"github.com/stretchr/testify/require"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"

	customv0alpha1 "github.com/grafana/grafana/apps/custom/pkg/apis/custom/v0alpha1"
	"github.com/grafana/grafana/apps/custom/pkg/manifests"
)

func componentsDef(api string) *customv0alpha1.CustomComponents {
	return &customv0alpha1.CustomComponents{
		ObjectMeta: metav1.ObjectMeta{Namespace: "stacks-1", Name: api + "." + manifests.Version},
		Spec: customv0alpha1.CustomComponentsSpec{Api: api, Version: manifests.Version,
			Schemas: map[string]any{"Summary": map[string]any{"type": "object"}},
		},
	}
}

func TestValidateCustomComponentsOwner(t *testing.T) {
	for name, tc := range callers {
		t.Run(name, func(t *testing.T) {
			v := newValidator(pluginStore(tc.caller))
			def := componentsDef("inventory")
			for _, req := range []*app.AdmissionRequest{
				{Action: resource.AdmissionActionCreate, Object: def},
				{Action: resource.AdmissionActionUpdate, Object: def, OldObject: def},
				{Action: resource.AdmissionActionDelete, OldObject: def},
			} {
				err := v.validateCustomComponents(t.Context(), req)
				if tc.owner {
					require.NoError(t, err)
				} else {
					requireForbidden(t, err)
				}
			}
		})
	}
}

func TestValidateCustomComponents(t *testing.T) {
	for name, tc := range map[string]struct {
		change func(*customv0alpha1.CustomComponents)
		want   string
	}{
		"valid":               {func(*customv0alpha1.CustomComponents) {}, ""},
		"wrong name":          {func(d *customv0alpha1.CustomComponents) { d.Name = "inventory" }, "name must be"},
		"unsupported version": {func(d *customv0alpha1.CustomComponents) { d.Spec.Version = "v2" }, "spec.version must be"},
		"missing API":         {func(d *customv0alpha1.CustomComponents) { d.Spec.Api = "missing"; d.Name = "missing.v0alpha1" }, `custom API "missing" not found`},
		"bad component name":  {func(d *customv0alpha1.CustomComponents) { d.Spec.Schemas["bad/name"] = map[string]any{} }, "invalid component name"},
		"null schema":         {func(d *customv0alpha1.CustomComponents) { d.Spec.Schemas["Summary"] = nil }, "must be an object"},
		"malformed schema": {func(d *customv0alpha1.CustomComponents) {
			d.Spec.Schemas["Summary"] = map[string]any{"properties": "invalid"}
		}, "invalid OpenAPI components"},
		"malformed response": {func(d *customv0alpha1.CustomComponents) {
			d.Spec.Responses = map[string]any{"OK": map[string]any{"description": true}}
		}, "invalid OpenAPI components"},
	} {
		t.Run(name, func(t *testing.T) {
			def := componentsDef("inventory")
			tc.change(def)
			err := newValidator(pluginStore(Caller{Plugin: ownerPlugin})).validateCustomComponents(t.Context(), &app.AdmissionRequest{Action: resource.AdmissionActionCreate, Object: def})
			if tc.want == "" {
				require.NoError(t, err)
			} else {
				require.ErrorContains(t, err, tc.want)
			}
		})
	}
}

func TestValidateCustomComponentsLifecycle(t *testing.T) {
	store := pluginStore(Caller{Plugin: ownerPlugin})
	v := newValidator(store)
	old := componentsDef("inventory")
	for _, field := range []string{"api", "version"} {
		changed := old.Copy().(*customv0alpha1.CustomComponents)
		if field == "api" {
			changed.Spec.Api = "plain"
		} else {
			changed.Spec.Version = "v2"
		}
		require.ErrorContains(t, v.validateCustomComponents(t.Context(), &app.AdmissionRequest{Action: resource.AdmissionActionUpdate, Object: changed, OldObject: old}), "spec.api and spec.version can't be changed")
	}
	store.components = []customv0alpha1.CustomComponents{*old}
	require.ErrorContains(t, v.validateCustomAPI(t.Context(), &app.AdmissionRequest{Action: resource.AdmissionActionDelete, OldObject: pluginAPI("stacks-1", "inventory", ownerPlugin)}), "custom components inventory.v0alpha1; delete them first")
	require.NoError(t, v.validateCustomComponents(t.Context(), &app.AdmissionRequest{Action: resource.AdmissionActionDelete, OldObject: componentsDef("missing")}))
	require.NoError(t, v.validateCustomComponents(t.Context(), &app.AdmissionRequest{Action: resource.AdmissionActionCreate, Object: componentsDef("plain")}))
}
