package app

import (
	"context"
	"errors"
	"strings"
	"testing"

	"github.com/grafana/grafana-app-sdk/app"
	"github.com/grafana/grafana-app-sdk/resource"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime/schema"

	customv0alpha1 "github.com/grafana/grafana/apps/custom/pkg/apis/custom/v0alpha1"
	"github.com/grafana/grafana/apps/custom/pkg/manifests"
)

type fakeStore struct {
	apis    map[resource.Identifier]*customv0alpha1.CustomAPI
	kinds   []customv0alpha1.CustomKind
	routes  []customv0alpha1.CustomRoutes
	listErr error
	// caller is who the validator sees writing.
	caller Caller
}

func (f *fakeStore) GetCustomAPI(_ context.Context, namespace, name string) (*customv0alpha1.CustomAPI, error) {
	if g, ok := f.apis[resource.Identifier{Namespace: namespace, Name: name}]; ok {
		return g, nil
	}
	return nil, apierrors.NewNotFound(schema.GroupResource{Group: customv0alpha1.APIGroup, Resource: "customapis"}, name)
}

func (f *fakeStore) ListCustomKinds(_ context.Context, namespace string) ([]customv0alpha1.CustomKind, error) {
	if f.listErr != nil {
		return nil, f.listErr
	}
	var out []customv0alpha1.CustomKind
	for _, k := range f.kinds {
		if k.Namespace == namespace {
			out = append(out, k)
		}
	}
	return out, nil
}

func (f *fakeStore) GetCustomRoutes(_ context.Context, namespace, name string) (*customv0alpha1.CustomRoutes, error) {
	for i := range f.routes {
		if f.routes[i].Namespace == namespace && f.routes[i].Name == name {
			return &f.routes[i], nil
		}
	}
	return nil, apierrors.NewNotFound(schema.GroupResource{Group: customv0alpha1.APIGroup, Resource: "customroutes"}, name)
}

func newValidator(store *fakeStore) *validator {
	return &validator{store: store, caller: func(context.Context) Caller { return store.caller }}
}

func storeWithAPI(namespace, name string) *fakeStore {
	g := customAPI(namespace, name)
	return &fakeStore{apis: map[resource.Identifier]*customv0alpha1.CustomAPI{
		{Namespace: namespace, Name: name}: g,
	}}
}

func customAPI(namespace, name string) *customv0alpha1.CustomAPI {
	return &customv0alpha1.CustomAPI{
		ObjectMeta: metav1.ObjectMeta{Namespace: namespace, Name: name},
		Spec:       customv0alpha1.CustomAPISpec{Title: "Inventory"},
	}
}

func kindDef(namespace, api, kind, resource string) *customv0alpha1.CustomKind {
	return &customv0alpha1.CustomKind{
		ObjectMeta: metav1.ObjectMeta{Namespace: namespace, Name: manifests.KindName(api, resource)},
		Spec: customv0alpha1.CustomKindSpec{
			Api:      api,
			Kind:     kind,
			Resource: resource,
			Versions: []customv0alpha1.CustomKindKindVersion{{
				Name: manifests.Version,
				Schema: map[string]any{
					"type":       "object",
					"properties": map[string]any{"title": map[string]any{"type": "string"}},
				},
			}},
		},
	}
}

func TestValidateCustomAPI(t *testing.T) {
	for name, tc := range map[string]struct {
		mutate  func(*customv0alpha1.CustomAPI)
		wantErr string
	}{
		"valid": {},
		"name with dots": {
			mutate:  func(g *customv0alpha1.CustomAPI) { g.Name = "a.b" },
			wantErr: "must be a DNS label",
		},
		"name with capitals": {
			mutate:  func(g *customv0alpha1.CustomAPI) { g.Name = "Inventory" },
			wantErr: "must be a DNS label",
		},
		"longest name and namespace": {
			mutate: func(g *customv0alpha1.CustomAPI) {
				g.Name = strings.Repeat("a", 15)
				g.Namespace = strings.Repeat("b", 63)
			},
		},
		"name too long": {
			mutate:  func(g *customv0alpha1.CustomAPI) { g.Name = strings.Repeat("a", 16) },
			wantErr: "must be at most 15 characters",
		},
		"missing title": {
			mutate:  func(g *customv0alpha1.CustomAPI) { g.Spec.Title = " " },
			wantErr: "spec.title is required",
		},
	} {
		t.Run(name, func(t *testing.T) {
			g := customAPI("stacks-1", "inventory")
			if tc.mutate != nil {
				tc.mutate(g)
			}
			err := newValidator(&fakeStore{}).validateCustomAPI(t.Context(), &app.AdmissionRequest{
				Action: resource.AdmissionActionCreate,
				Object: g,
			})
			if tc.wantErr == "" {
				require.NoError(t, err)
				return
			}
			assert.ErrorContains(t, err, tc.wantErr)
		})
	}
}

func TestValidateCustomAPIDelete(t *testing.T) {
	store := &fakeStore{kinds: []customv0alpha1.CustomKind{
		*kindDef("stacks-1", "inventory", "Widget", "widgets"),
		*kindDef("stacks-1", "other", "Part", "parts"),
		*kindDef("stacks-2", "unused", "Part", "parts"),
	}}
	v := newValidator(store)
	del := func(name string) error {
		return v.validateCustomAPI(t.Context(), &app.AdmissionRequest{
			Action:    resource.AdmissionActionDelete,
			OldObject: customAPI("stacks-1", name),
		})
	}

	assert.ErrorContains(t, del("inventory"), `custom API "inventory" is used by custom kinds inventory.widgets`)
	assert.NoError(t, del("unused"), "a CustomAPI of the same name in another namespace doesn't count")

	store.listErr = errors.New("boom")
	assert.ErrorContains(t, del("unused"), "listing custom kinds: boom")
}

func TestValidateCustomKind(t *testing.T) {
	for name, tc := range map[string]struct {
		mutate func(*customv0alpha1.CustomKind)
		// storedAPI is the CustomAPI in the definition's namespace; inventory if empty.
		storedAPI string
		wantErr   string
	}{
		"valid": {
			mutate: func(k *customv0alpha1.CustomKind) { k.Name = "inventory.widgets" },
		},
		"vendor schema extensions": {
			mutate: func(k *customv0alpha1.CustomKind) {
				k.Spec.Versions[0].Schema["x-catalog-type"] = "entity"
				k.Spec.Versions[0].Schema["properties"].(map[string]any)["title"].(map[string]any)["x-catalog-ref"] = map[string]any{"kind": "Team"}
			},
		},
		"resource-first name": {
			mutate:  func(k *customv0alpha1.CustomKind) { k.Name = "widgets.inventory" },
			wantErr: `name must be "inventory.widgets"`,
		},
		"name has a different api": {
			mutate:  func(k *customv0alpha1.CustomKind) { k.Name = "other.widgets" },
			wantErr: `name must be "inventory.widgets"`,
		},
		"name has a different resource": {
			mutate:  func(k *customv0alpha1.CustomKind) { k.Name = "inventory.gadgets" },
			wantErr: `name must be "inventory.widgets"`,
		},
		"api not a DNS label": {
			mutate:  func(k *customv0alpha1.CustomKind) { k.Spec.Api = "In_ventory"; k.Name = "In_ventory.widgets" },
			wantErr: "spec.api",
		},
		"kind not capitalized": {
			mutate:  func(k *customv0alpha1.CustomKind) { k.Spec.Kind = "widget" },
			wantErr: "spec.kind",
		},
		"resource not a DNS label": {
			mutate:  func(k *customv0alpha1.CustomKind) { k.Spec.Resource = "Widgets"; k.Name = "inventory.Widgets" },
			wantErr: "spec.resource",
		},
		"name doesn't match": {
			mutate:  func(k *customv0alpha1.CustomKind) { k.Name = "widget" },
			wantErr: `name must be "inventory.widgets"`,
		},
		"missing api": {
			mutate:  func(k *customv0alpha1.CustomKind) { k.Spec.Api = "missing"; k.Name = "missing.widgets" },
			wantErr: `custom API "missing" not found`,
		},
		"folder scoped": {
			mutate:  func(k *customv0alpha1.CustomKind) { folderScoped := true; k.Spec.FolderScoped = &folderScoped },
			wantErr: "spec.folderScoped isn't supported yet",
		},
		"search endpoints disabled": {
			mutate: func(k *customv0alpha1.CustomKind) {
				k.Spec.Search = &customv0alpha1.CustomKindKindSearch{Endpoint: new(false), Trash: new(false), Hybrid: new(false), Global: new(false)}
			},
		},
		"hybrid search": {
			mutate: func(k *customv0alpha1.CustomKind) {
				k.Spec.Search = &customv0alpha1.CustomKindKindSearch{Hybrid: new(true)}
			},
			wantErr: "spec.search.hybrid isn't supported yet",
		},
		"trash search": {
			mutate: func(k *customv0alpha1.CustomKind) {
				k.Spec.Search = &customv0alpha1.CustomKindKindSearch{Trash: new(true)}
			},
			wantErr: "spec.search.trash isn't supported yet",
		},
		"global search": {
			mutate: func(k *customv0alpha1.CustomKind) {
				k.Spec.Search = &customv0alpha1.CustomKindKindSearch{Global: new(true)}
			},
			wantErr: "spec.search.global isn't supported yet",
		},
		"ui without routes": {
			// Labels and icon need no plugin: they don't link anywhere.
			mutate: func(k *customv0alpha1.CustomKind) {
				k.Spec.Extensions = &customv0alpha1.CustomKindKindExtensions{
					Provisioning: &customv0alpha1.CustomKindKindProvisioning{Enabled: new(false)},
					Ui:           &customv0alpha1.CustomKindKindUI{Icon: new("cube"), Label: new("widget"), LabelPlural: new("widgets")},
				}
			},
		},
		"ui icon not an icon name": {
			mutate: func(k *customv0alpha1.CustomKind) {
				k.Spec.Extensions = &customv0alpha1.CustomKindKindExtensions{Ui: &customv0alpha1.CustomKindKindUI{Icon: new("<b>")}}
			},
			wantErr: "spec.extensions.ui.icon",
		},
		"ui label empty": {
			mutate: func(k *customv0alpha1.CustomKind) {
				k.Spec.Extensions = &customv0alpha1.CustomKindKindExtensions{Ui: &customv0alpha1.CustomKindKindUI{Label: new("")}}
			},
			wantErr: "spec.extensions.ui.label must be 1 to 63 characters",
		},
		"ui plural label too long": {
			mutate: func(k *customv0alpha1.CustomKind) {
				k.Spec.Extensions = &customv0alpha1.CustomKindKindExtensions{Ui: &customv0alpha1.CustomKindKindUI{LabelPlural: new(strings.Repeat("w", 64))}}
			},
			wantErr: "spec.extensions.ui.labelPlural must be 1 to 63 characters",
		},
		"ui route without a plugin": {
			mutate: func(k *customv0alpha1.CustomKind) {
				k.Spec.Extensions = &customv0alpha1.CustomKindKindExtensions{Ui: &customv0alpha1.CustomKindKindUI{CreateRoute: new("/a/inventory/widgets/new")}}
			},
			wantErr: "spec.extensions.ui routes need a custom API with a plugin",
		},
		"wrong version": {
			mutate:  func(k *customv0alpha1.CustomKind) { k.Spec.Versions[0].Name = "v1" },
			wantErr: "exactly one version, v0alpha1, is required",
		},
		"invalid schema": {
			mutate: func(k *customv0alpha1.CustomKind) {
				k.Spec.Versions[0].Schema = map[string]any{"type": "object", "properties": "nope"}
			},
			wantErr: "invalid schema",
		},
		"schema with a reference": {
			mutate: func(k *customv0alpha1.CustomKind) {
				k.Spec.Versions[0].Schema = map[string]any{"$ref": "#/components/schemas/missing"}
			},
			wantErr: "invalid schema: spec.versions[0].schema: $ref is not supported",
		},
		"schema with a recursive reference": {
			mutate: func(k *customv0alpha1.CustomKind) {
				k.Spec.Versions[0].Schema = map[string]any{"type": "object", "properties": map[string]any{
					"child": map[string]any{"$ref": "#"},
				}}
			},
			wantErr: "invalid schema: spec.versions[0].schema.properties.child: $ref is not supported",
		},
		"schema with definitions": {
			mutate: func(k *customv0alpha1.CustomKind) {
				k.Spec.Versions[0].Schema = map[string]any{
					"type":       "object",
					"$defs":      map[string]any{"name": map[string]any{"type": "string"}},
					"properties": map[string]any{"title": map[string]any{"$ref": "#/$defs/name"}},
				}
			},
			wantErr: "invalid schema: spec.versions[0].schema: $defs is not supported",
		},
		"schema keyword serving drops": {
			mutate: func(k *customv0alpha1.CustomKind) {
				k.Spec.Versions[0].Schema = map[string]any{"type": "object", "properties": map[string]any{
					"title": map[string]any{"type": "string", "const": "fixed"},
				}}
			},
			wantErr: "invalid schema: spec.versions[0].schema.properties.title: const is not supported",
		},
		"longest names": {
			// The longest RBAC action, <group>/<resource>:delete, is 132 characters.
			mutate: func(k *customv0alpha1.CustomKind) {
				k.Namespace = strings.Repeat("b", 63)
				k.Spec.Api = strings.Repeat("a", 15)
				k.Spec.Kind = "K" + strings.Repeat("k", 30)
				k.Spec.Resource = strings.Repeat("c", 31)
				k.Name = manifests.KindName(k.Spec.Api, k.Spec.Resource)
			},
			storedAPI: strings.Repeat("a", 15),
		},
		"api name too long": {
			mutate: func(k *customv0alpha1.CustomKind) {
				k.Spec.Api = strings.Repeat("a", 16)
				k.Name = manifests.KindName(k.Spec.Api, k.Spec.Resource)
			},
			wantErr: "spec.api \"aaaaaaaaaaaaaaaa\" must be at most 15 characters",
		},
		"kind too long": {
			mutate:  func(k *customv0alpha1.CustomKind) { k.Spec.Kind = "K" + strings.Repeat("k", 31) },
			wantErr: "must be at most 31 characters",
		},
		"resource too long": {
			mutate: func(k *customv0alpha1.CustomKind) {
				k.Spec.Resource = strings.Repeat("c", 32)
				k.Name = manifests.KindName(k.Spec.Api, k.Spec.Resource)
			},
			wantErr: "must be at most 31 characters",
		},
	} {
		t.Run(name, func(t *testing.T) {
			k := kindDef("stacks-1", "inventory", "Widget", "widgets")
			if tc.mutate != nil {
				tc.mutate(k)
			}
			storedAPI := tc.storedAPI
			if storedAPI == "" {
				storedAPI = "inventory"
			}
			store := storeWithAPI(k.Namespace, storedAPI)
			err := newValidator(store).validateCustomKind(t.Context(), &app.AdmissionRequest{
				Action: resource.AdmissionActionCreate,
				Object: k,
			})
			if tc.wantErr == "" {
				require.NoError(t, err)
				return
			}
			assert.ErrorContains(t, err, tc.wantErr)
		})
	}
}

func TestValidateCustomKindDuplicateKind(t *testing.T) {
	store := storeWithAPI("stacks-1", "inventory")
	store.kinds = []customv0alpha1.CustomKind{*kindDef("stacks-1", "inventory", "Widget", "widgets")}
	v := newValidator(store)

	err := v.validateCustomKind(t.Context(), &app.AdmissionRequest{
		Action: resource.AdmissionActionCreate,
		Object: kindDef("stacks-1", "inventory", "Widget", "gizmos"),
	})
	assert.ErrorContains(t, err, `kind "Widget" is already declared in custom API "inventory" by inventory.widgets`)

	// Updating the definition that declares the kind isn't a duplicate of itself.
	existing := kindDef("stacks-1", "inventory", "Widget", "widgets")
	err = v.validateCustomKind(t.Context(), &app.AdmissionRequest{
		Action:    resource.AdmissionActionUpdate,
		Object:    existing,
		OldObject: kindDef("stacks-1", "inventory", "Widget", "widgets"),
	})
	assert.NoError(t, err)
}

func TestValidateCustomKindUpdate(t *testing.T) {
	store := storeWithAPI("stacks-1", "inventory")
	v := newValidator(store)
	old := kindDef("stacks-1", "inventory", "Widget", "widgets")

	// The api, kind and resource are fixed once a CustomKind exists. Each change
	// keeps the object's name, so the immutability rule refuses it, not the name
	// rule.
	for name, mutate := range map[string]func(*customv0alpha1.CustomKind){
		"api":      func(k *customv0alpha1.CustomKind) { k.Spec.Api = "other" },
		"kind":     func(k *customv0alpha1.CustomKind) { k.Spec.Kind = "Gizmo" },
		"resource": func(k *customv0alpha1.CustomKind) { k.Spec.Resource = "gizmos" },
	} {
		t.Run("changing the "+name, func(t *testing.T) {
			changed := kindDef("stacks-1", "inventory", "Widget", "widgets")
			mutate(changed)
			err := v.validateCustomKind(t.Context(), &app.AdmissionRequest{
				Action:    resource.AdmissionActionUpdate,
				Object:    changed,
				OldObject: old,
			})
			assert.ErrorContains(t, err, "spec.api, spec.kind and spec.resource can't be changed")
		})
	}

	t.Run("changing the schema", func(t *testing.T) {
		schemaChange := kindDef("stacks-1", "inventory", "Widget", "widgets")
		schemaChange.Spec.Versions[0].Schema = map[string]any{"type": "object"}
		err := v.validateCustomKind(t.Context(), &app.AdmissionRequest{
			Action:    resource.AdmissionActionUpdate,
			Object:    schemaChange,
			OldObject: old,
		})
		assert.NoError(t, err)
	})
}

func TestValidateCustomKindServingNames(t *testing.T) {
	for _, tc := range []struct{ kind, resource, want string }{
		{"Status", "statuses", "reserved kind name"},
		{"WatchEvent", "events", "reserved kind name"},
		{"HealthCheckResult", "healthchecks", "reserved kind name"},
		{"Widget", "app", "reserved resource name"},
	} {
		t.Run(tc.kind, func(t *testing.T) {
			v := newValidator(storeWithAPI("stacks-1", "inventory"))
			err := v.validateCustomKind(t.Context(), &app.AdmissionRequest{
				Action: resource.AdmissionActionCreate,
				Object: kindDef("stacks-1", "inventory", tc.kind, tc.resource),
			})
			require.ErrorContains(t, err, tc.want)
		})
	}
	for _, existing := range []string{"Widget", "WidgetList"} {
		t.Run(existing, func(t *testing.T) {
			added := "WidgetList"
			if existing == added {
				added = "Widget"
			}
			store := storeWithAPI("stacks-1", "inventory")
			store.kinds = []customv0alpha1.CustomKind{*kindDef("stacks-1", "inventory", existing, "existing")}
			v := newValidator(store)
			err := v.validateCustomKind(t.Context(), &app.AdmissionRequest{
				Action: resource.AdmissionActionCreate,
				Object: kindDef("stacks-1", "inventory", added, "added"),
			})
			require.ErrorContains(t, err, "reserved kind name")
		})
	}
}
