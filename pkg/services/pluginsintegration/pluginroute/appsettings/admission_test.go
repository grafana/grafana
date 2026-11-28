package appsettings

import (
	"context"
	"net/http"
	"sync"
	"testing"

	claims "github.com/grafana/authlib/types"
	"github.com/stretchr/testify/require"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/apimachinery/pkg/runtime/schema"
	"k8s.io/apiserver/pkg/admission"
	"k8s.io/apiserver/pkg/warning"
	"k8s.io/kube-openapi/pkg/validation/spec"

	"github.com/grafana/grafana-app-sdk/resource"
	"github.com/grafana/grafana-plugin-sdk-go/experimental/pluginschema"
	common "github.com/grafana/grafana/pkg/apimachinery/apis/common/v0alpha1"
	"github.com/grafana/grafana/pkg/apimachinery/identity"
	"github.com/grafana/grafana/pkg/apimachinery/utils"
	apppluginV0 "github.com/grafana/grafana/pkg/apis/appplugin/v0alpha1"
	"github.com/grafana/grafana/pkg/services/pluginsintegration/pluginsettings"
	"github.com/grafana/grafana/pkg/services/pluginsintegration/settingsschema"
	"github.com/grafana/grafana/pkg/storage/legacysql/dualwrite"
)

var settingsGVR = schema.GroupVersionResource{Group: admissionPluginID, Version: apppluginV0.VERSION, Resource: apppluginV0.APP_RESOURCE_NAME}

const admissionPluginID = "test-app"

const admissionSchema = `{"settings":{"spec":{"type":"object","required":["url"],"properties":{
	"url":{"type":"string","format":"uri"},
	"region":{"type":"string","x-grafana-managed":"cloud-optional"},
	"tier":{"type":"string","x-grafana-managed":"cloud"},
	"plan":{"type":"string"},
	"apiKey":{"type":"string","writeOnly":true}}},
	"secureValues":[{"key":"apiKey","required":true}]}}`

func admissionBuilder(t *testing.T, mode string) *Builder {
	t.Helper()
	s, err := settingsschema.Parse([]byte(admissionSchema))
	require.NoError(t, err)
	return &Builder{
		group:   admissionPluginID,
		schemas: map[string]*pluginschema.PluginSchema{"v0alpha1": {SettingsSchema: s}},
		opts:    Options{SchemaValidation: mode},
	}
}

func settingsObject(jsonData map[string]any, secure resource.InlineSecureValues, annotations map[string]string) *apppluginV0.Settings {
	return &apppluginV0.Settings{
		ObjectMeta: metav1.ObjectMeta{Name: apppluginV0.INSTANCE_NAME, Namespace: "default", Annotations: annotations},
		Spec:       apppluginV0.SettingsSpec{Enabled: true, JsonData: common.Unstructured{Object: jsonData}},
		Secure:     secure,
	}
}

func storedKey() resource.InlineSecureValues {
	return resource.InlineSecureValues{"apiKey": {Name: "inline-1"}}
}

func newKey(v string) resource.InlineSecureValues {
	return resource.InlineSecureValues{"apiKey": {Create: resource.NewSecretValue(v)}}
}

func settingsAttributes(obj, old *apppluginV0.Settings, fieldManager string) admission.Attributes {
	gvr := settingsGVR
	gvk := gvr.GroupVersion().WithKind("Settings")
	op := admission.Create
	var options runtime.Object = &metav1.CreateOptions{FieldManager: fieldManager}
	var oldObj runtime.Object
	if old != nil {
		op, oldObj = admission.Update, old
		options = &metav1.UpdateOptions{FieldManager: fieldManager}
	}
	return admission.NewAttributesRecord(obj, oldObj, gvk, "default", apppluginV0.INSTANCE_NAME, gvr, "", op, options, false, nil)
}

func asUser(admin bool) context.Context {
	return identity.WithRequester(context.Background(), &identity.StaticRequester{
		Type: claims.TypeUser, UserID: 2, UserUID: "u2", OrgID: 1, IsGrafanaAdmin: admin,
	})
}

func asService() context.Context {
	return identity.WithRequester(context.Background(), &identity.StaticRequester{
		Type: claims.TypeAccessPolicy, UserUID: "stack-state-service", OrgID: 1,
	})
}

// admit runs mutation then validation, as the API server does.
func admit(ctx context.Context, b *Builder, a admission.Attributes) error {
	if err := b.Mutate(ctx, a, nil); err != nil {
		return err
	}
	return b.Validate(ctx, a, nil)
}

type warnings struct {
	mu   sync.Mutex
	list []string
}

func (w *warnings) AddWarning(_, text string) {
	w.mu.Lock()
	defer w.mu.Unlock()
	w.list = append(w.list, text)
}

func statusOf(t *testing.T, err error) metav1.Status {
	t.Helper()
	var status apierrors.APIStatus
	require.ErrorAs(t, err, &status)
	return status.Status()
}

func causes(t *testing.T, err error) map[string]string {
	t.Helper()
	st := statusOf(t, err)
	require.Equal(t, int32(http.StatusUnprocessableEntity), st.Code)
	out := map[string]string{}
	for _, c := range st.Details.Causes {
		out[c.Field] = c.Message
	}
	return out
}

func TestAdmission_SchemaValidation(t *testing.T) {
	ctx := asUser(false)

	t.Run("enforce: a valid create passes", func(t *testing.T) {
		b := admissionBuilder(t, SchemaValidationEnforce)
		obj := settingsObject(map[string]any{"url": "https://example.com", "extra": 1}, newKey("k"), nil)
		require.NoError(t, admit(ctx, b, settingsAttributes(obj, nil, "")))
	})

	t.Run("enforce: an invalid create is refused with causes and no values", func(t *testing.T) {
		b := admissionBuilder(t, SchemaValidationEnforce)
		const canary = "LEAK-CANARY"
		obj := settingsObject(map[string]any{"url": canary, "apiKey": canary},
			resource.InlineSecureValues{"sneaky": {Create: resource.NewSecretValue(canary)}}, nil)
		err := admit(ctx, b, settingsAttributes(obj, nil, ""))
		got := causes(t, err)
		require.Equal(t, map[string]string{
			"spec.jsonData.url":    "Invalid value: must be a valid URI",
			"spec.jsonData.apiKey": "Invalid value: must be set as a secure value",
			"secure.sneaky":        "Invalid value: is not a secure value this plugin declares",
			"secure.apiKey":        "Required value",
		}, got)
		require.NotContains(t, err.Error(), canary)
	})

	t.Run("enforce: an update keeping the stored secret satisfies required", func(t *testing.T) {
		b := admissionBuilder(t, SchemaValidationEnforce)
		old := settingsObject(map[string]any{"url": "https://a.example"}, storedKey(), nil)
		obj := settingsObject(map[string]any{"url": "https://b.example"}, nil, nil)
		require.NoError(t, admit(ctx, b, settingsAttributes(obj, old, "")))

		removed := settingsObject(map[string]any{"url": "https://b.example"}, resource.InlineSecureValues{"apiKey": {Remove: true}}, nil)
		require.Equal(t, map[string]string{"secure.apiKey": "Required value"}, causes(t, admit(ctx, b, settingsAttributes(removed, old, ""))))
	})

	t.Run("enforce: a secret the write leaves out is kept, as storage keeps it", func(t *testing.T) {
		b := admissionBuilder(t, SchemaValidationEnforce)
		old := settingsObject(map[string]any{"url": "https://a.example"}, resource.InlineSecureValues{
			"apiKey": {Name: "inline-1"}, "legacy": {Name: "inline-2"},
		}, nil)
		for name, secure := range map[string]resource.InlineSecureValues{
			"empty":               {},
			"another key removed": {"legacy": {Remove: true}},
		} {
			obj := settingsObject(map[string]any{"url": "https://b.example"}, secure, nil)
			require.NoError(t, admit(ctx, b, settingsAttributes(obj, old, "")), name)
		}
	})

	t.Run("a mirrored dual-write copy is neither checked nor changed", func(t *testing.T) {
		b := admissionBuilder(t, SchemaValidationEnforce)
		mirrored := dualwrite.WithMirroredUpdate(ctx)
		old := managedStored()
		obj := settingsObject(map[string]any{"url": "not a uri", "tier": "free", "region": "us"}, nil, nil)
		require.NoError(t, admit(mirrored, b, settingsAttributes(obj, old, "")))
		require.Nil(t, obj.Annotations, "the mutator leaves the copy alone")

		require.Error(t, admit(ctx, b, settingsAttributes(obj, old, "")), "the same write is refused when it is not a copy")
	})

	t.Run("an enable toggle is not held to the schema", func(t *testing.T) {
		b := admissionBuilder(t, SchemaValidationEnforce)
		old := settingsObject(nil, nil, nil)
		old.Spec.Enabled = false
		require.NoError(t, admit(ctx, b, settingsAttributes(settingsObject(nil, nil, nil), old, "")))
		require.NoError(t, admit(ctx, b, settingsAttributes(settingsObject(nil, nil, nil), nil, "")), "a create with nothing but enabled")

		stale := settingsObject(map[string]any{"url": "not a uri"}, storedKey(), nil)
		require.NoError(t, admit(ctx, b, settingsAttributes(settingsObject(map[string]any{"url": "not a uri"}, storedKey(), nil), stale, "")))
	})

	t.Run("warn: accepted, with a warning header and no values", func(t *testing.T) {
		b := admissionBuilder(t, "")
		rec := &warnings{}
		wctx := warning.WithWarningRecorder(ctx, rec)
		obj := settingsObject(map[string]any{"url": "LEAK-CANARY"}, newKey("k"), nil)
		require.NoError(t, admit(wctx, b, settingsAttributes(obj, nil, "")))
		require.Equal(t, []string{"spec.jsonData.url must be a valid URI"}, rec.list)
	})

	t.Run("enforce: a manager write is only warned about", func(t *testing.T) {
		b := admissionBuilder(t, SchemaValidationEnforce)
		rec := &warnings{}
		obj := settingsObject(map[string]any{"region": "eu"}, newKey("k"), managedAnnotations(`["region"]`, `["apiKey"]`))
		require.NoError(t, admit(warning.WithWarningRecorder(asService(), rec), b, settingsAttributes(obj, nil, "settings.yaml")))
		require.Equal(t, []string{"spec.jsonData.url is required"}, rec.list)

		user := settingsObject(map[string]any{"region": "eu"}, newKey("k"), nil)
		require.Equal(t, map[string]string{"spec.jsonData.url": "Required value"}, causes(t, admit(ctx, b, settingsAttributes(user, nil, ""))), "others are still refused")
	})

	t.Run("off: nothing is checked", func(t *testing.T) {
		b := admissionBuilder(t, SchemaValidationOff)
		obj := settingsObject(map[string]any{"url": "nope"}, nil, nil)
		require.NoError(t, admit(ctx, b, settingsAttributes(obj, nil, "")))
	})

	t.Run("a plugin without a schema is not checked", func(t *testing.T) {
		b := &Builder{group: admissionPluginID, opts: Options{SchemaValidation: SchemaValidationEnforce}}
		obj := settingsObject(map[string]any{"anything": 1}, resource.InlineSecureValues{"x": {Create: "y"}}, nil)
		require.NoError(t, admit(ctx, b, settingsAttributes(obj, nil, "")))
	})

	t.Run("other resources and subresources are left alone", func(t *testing.T) {
		b := admissionBuilder(t, SchemaValidationEnforce)
		obj := settingsObject(map[string]any{"url": "nope"}, nil, nil)
		gvr := settingsGVR
		a := admission.NewAttributesRecord(obj, nil, gvr.GroupVersion().WithKind("Settings"), "default", "instance", gvr, "status", admission.Create, nil, false, nil)
		require.NoError(t, admit(ctx, b, a))
	})
}

func managedAnnotations(keys, secrets string, extra ...string) map[string]string {
	out := map[string]string{
		utils.AnnoKeyManagerKind:             string(utils.ManagerKindFileProvisioning),
		utils.AnnoKeyManagerIdentity:         "settings.yaml",
		settingsschema.AnnoKeyManagedKeys:    keys,
		settingsschema.AnnoKeyManagedSecrets: secrets,
	}
	for i := 0; i+1 < len(extra); i += 2 {
		out[extra[i]] = extra[i+1]
	}
	return out
}

func managedStored() *apppluginV0.Settings {
	return settingsObject(
		map[string]any{"url": "https://a.example", "region": "eu", "tier": "pro", "plan": "user-plan"},
		storedKey(),
		managedAnnotations(`["region","tier","url"]`, `["apiKey"]`),
	)
}

func TestAdmission_Locks(t *testing.T) {
	b := admissionBuilder(t, SchemaValidationEnforce)
	user := asUser(false)

	edit := func(kv ...any) *apppluginV0.Settings {
		obj := managedStored()
		obj.Spec.JsonData.Object = map[string]any{"url": "https://a.example", "region": "eu", "tier": "pro", "plan": "user-plan"}
		for i := 0; i < len(kv); i += 2 {
			obj.Spec.JsonData.Object[kv[i].(string)] = kv[i+1]
		}
		return obj
	}
	forbidden := func(t *testing.T, err error, field string) {
		t.Helper()
		st := statusOf(t, err)
		require.Equal(t, int32(http.StatusForbidden), st.Code)
		require.Contains(t, st.Message, field)
	}

	t.Run("a user may change an unmanaged key", func(t *testing.T) {
		require.NoError(t, admit(user, b, settingsAttributes(edit("plan", "other"), managedStored(), "")))
	})

	t.Run("a user may not change a locked key", func(t *testing.T) {
		for _, key := range []string{"tier", "url"} {
			err := admit(user, b, settingsAttributes(edit(key, "https://changed.example"), managedStored(), ""))
			forbidden(t, err, "spec.jsonData."+key)
			require.NotContains(t, err.Error(), "changed.example")
		}
	})

	t.Run("a user may not change a managed secret", func(t *testing.T) {
		obj := edit()
		obj.Secure = newKey("LEAK")
		err := admit(user, b, settingsAttributes(obj, managedStored(), ""))
		forbidden(t, err, "secure.apiKey")
		require.NotContains(t, err.Error(), "LEAK")

		kept := edit()
		kept.Secure = storedKey()
		require.NoError(t, admit(user, b, settingsAttributes(kept, managedStored(), "")), "sending the stored name back keeps it")
	})

	t.Run("a refusal names each locked field in a cause", func(t *testing.T) {
		obj := edit("tier", "free", "url", "https://changed.example")
		obj.Secure = newKey("LEAK")
		st := statusOf(t, admit(user, b, settingsAttributes(obj, managedStored(), "")))
		require.Equal(t, int32(http.StatusForbidden), st.Code)
		forbiddenCause := func(f string) metav1.StatusCause {
			return metav1.StatusCause{Type: "FieldValueForbidden", Field: f, Message: "Managed by file-provisioning (settings.yaml)"}
		}
		require.ElementsMatch(t, []metav1.StatusCause{
			forbiddenCause("spec.jsonData.tier"), forbiddenCause("spec.jsonData.url"), forbiddenCause("secure.apiKey"),
		}, st.Details.Causes)
	})

	t.Run("managerAllowsEdits unlocks", func(t *testing.T) {
		stored := managedStored()
		stored.Annotations[utils.AnnoKeyManagerAllowsEdits] = "true"
		obj := edit("tier", "free")
		obj.Annotations[utils.AnnoKeyManagerAllowsEdits] = "true"
		require.NoError(t, admit(user, b, settingsAttributes(obj, stored, "")))
	})

	t.Run("a user change of a cloud-optional key takes it over", func(t *testing.T) {
		obj := edit("region", "us")
		require.NoError(t, admit(user, b, settingsAttributes(obj, managedStored(), "")))
		require.Equal(t, `["tier","url"]`, obj.Annotations[settingsschema.AnnoKeyManagedKeys])
		require.Equal(t, "us", obj.Spec.JsonData.Object["region"])
	})

	t.Run("a replace without annotations keeps the manager", func(t *testing.T) {
		obj := edit("region", "us")
		obj.Annotations = nil
		require.NoError(t, admit(user, b, settingsAttributes(obj, managedStored(), "")))
		require.Equal(t, "settings.yaml", obj.Annotations[utils.AnnoKeyManagerIdentity])
		require.Equal(t, `["tier","url"]`, obj.Annotations[settingsschema.AnnoKeyManagedKeys])
	})

	t.Run("a user may not change the manager annotations", func(t *testing.T) {
		for key, value := range map[string]string{
			utils.AnnoKeyManagerKind:             "kubectl",
			utils.AnnoKeyManagerIdentity:         "me",
			utils.AnnoKeyManagerAllowsEdits:      "true",
			settingsschema.AnnoKeyManagedKeys:    `[]`,
			settingsschema.AnnoKeyManagedSecrets: `[]`,
		} {
			obj := edit()
			obj.Annotations[key] = value
			forbidden(t, admit(user, b, settingsAttributes(obj, managedStored(), "")), key)
		}
	})

	t.Run("naming the manager is not enough without a trusted identity", func(t *testing.T) {
		forbidden(t, admit(user, b, settingsAttributes(edit("tier", "free"), managedStored(), "settings.yaml")), "spec.jsonData.tier")
	})

	t.Run("a user may not make settings managed", func(t *testing.T) {
		obj := settingsObject(map[string]any{"url": "https://a.example"}, newKey("k"), managedAnnotations(`["url"]`, `[]`))
		forbidden(t, admit(user, b, settingsAttributes(obj, nil, "settings.yaml")), utils.AnnoKeyManagerKind)
	})

	for name, ctx := range map[string]context.Context{"service": asService(), "server admin": asUser(true)} {
		t.Run(name+": a manager write may change locked keys, secrets and annotations", func(t *testing.T) {
			obj := edit("tier", "free")
			obj.Secure = newKey("rotated")
			obj.Annotations[settingsschema.AnnoKeyManagedKeys] = `["tier","url"]`
			require.NoError(t, admit(ctx, b, settingsAttributes(obj, managedStored(), "settings.yaml")))
		})

		t.Run(name+": a manager may create managed settings", func(t *testing.T) {
			obj := settingsObject(map[string]any{"url": "https://a.example"}, newKey("k"), managedAnnotations(`["url"]`, `["apiKey"]`))
			require.NoError(t, admit(ctx, b, settingsAttributes(obj, nil, "settings.yaml")))
		})
	}

	t.Run("a manager write keeps a cloud-optional value the user owns", func(t *testing.T) {
		stored := managedStored()
		stored.Annotations[settingsschema.AnnoKeyManagedKeys] = `["tier","url"]` // the user took region over
		obj := settingsObject(
			map[string]any{"url": "https://a.example", "region": "ap", "tier": "pro"},
			nil,
			managedAnnotations(`["region","tier","url"]`, `["apiKey"]`),
		)
		require.NoError(t, admit(asService(), b, settingsAttributes(obj, stored, "settings.yaml")))
		require.Equal(t, "eu", obj.Spec.JsonData.Object["region"])
		require.Equal(t, `["tier","url"]`, obj.Annotations[settingsschema.AnnoKeyManagedKeys])
	})

	t.Run("without a manager nothing is locked", func(t *testing.T) {
		stored := settingsObject(map[string]any{"url": "https://a.example", "tier": "pro"}, storedKey(), nil)
		obj := settingsObject(map[string]any{"url": "https://a.example", "tier": "free"}, newKey("k"), nil)
		require.NoError(t, admit(user, b, settingsAttributes(obj, stored, "")))
	})

	t.Run("a manager may not use a kind plugin settings cannot have", func(t *testing.T) {
		for _, kind := range []string{string(utils.ManagerKindRepo), string(utils.ManagerKindClassicFP), "made-up"} { //nolint:staticcheck
			obj := settingsObject(map[string]any{"url": "https://a.example"}, newKey("k"),
				managedAnnotations(`["url"]`, `[]`, utils.AnnoKeyManagerKind, kind))
			forbidden(t, admit(asService(), b, settingsAttributes(obj, nil, "settings.yaml")), utils.AnnoKeyManagerKind)
		}
	})

	t.Run("a manager may not hand the settings to another manager", func(t *testing.T) {
		for key, value := range map[string]string{
			utils.AnnoKeyManagerKind:     string(utils.ManagerKindTerraform),
			utils.AnnoKeyManagerIdentity: "other.yaml",
		} {
			obj := edit()
			obj.Annotations[key] = value
			forbidden(t, admit(asService(), b, settingsAttributes(obj, managedStored(), "settings.yaml")), "can not be changed")
		}
	})

	t.Run("a manager may release the settings", func(t *testing.T) {
		obj := edit("tier", "free")
		obj.Annotations = nil
		require.NoError(t, admit(asService(), b, settingsAttributes(obj, managedStored(), "settings.yaml")))
		require.Empty(t, obj.Annotations[utils.AnnoKeyManagerKind])
	})

	t.Run("an unusable schema locks every managed key", func(t *testing.T) {
		broken := &Builder{group: admissionPluginID, opts: Options{SchemaValidation: SchemaValidationEnforce},
			schemas: map[string]*pluginschema.PluginSchema{"v0alpha1": {SettingsSchema: &pluginschema.Settings{
				Spec: b.settingsSchema().Spec, SecureValues: []pluginschema.SecureValueInfo{{Key: "apiKey"}, {Key: "apiKey"}},
			}}}}
		forbidden(t, admit(user, broken, settingsAttributes(edit("region", "us"), managedStored(), "")), "spec.jsonData.region")
	})
}

// A schema the file guards refuse is not used, as the legacy endpoint does not use it.
func TestAdmission_UnusableSchemaIsNotValidated(t *testing.T) {
	jsonSpec := &spec.Schema{SchemaProps: spec.SchemaProps{Type: []string{"object"}, Required: []string{"url"},
		Properties: map[string]spec.Schema{"url": {SchemaProps: spec.SchemaProps{Type: []string{"string"}}}}}}
	// A secure value without a writeOnly property is refused by the guards.
	b := &Builder{group: admissionPluginID, opts: Options{SchemaValidation: SchemaValidationEnforce},
		schemas: map[string]*pluginschema.PluginSchema{"v0alpha1": {SettingsSchema: &pluginschema.Settings{
			Spec: jsonSpec, SecureValues: []pluginschema.SecureValueInfo{{Key: "token", Required: true}},
		}}}}
	obj := settingsObject(map[string]any{"url": float64(1)}, nil, nil)
	require.NoError(t, admit(asUser(false), b, settingsAttributes(obj, nil, "")))
	require.Nil(t, b.validator())
}

func TestAdmission_LegacySecrets(t *testing.T) {
	b := admissionBuilder(t, SchemaValidationEnforce)
	user := asUser(true)
	const listed = `["apiKey"]`
	stored := func() *apppluginV0.Settings {
		return settingsObject(map[string]any{"url": "https://a.example"}, nil, map[string]string{pluginsettings.AnnoKeyLegacySecrets: listed})
	}
	forbidden := func(t *testing.T, err error) {
		t.Helper()
		st := statusOf(t, err)
		require.Equal(t, int32(http.StatusForbidden), st.Code)
		require.Contains(t, st.Message, pluginsettings.AnnoKeyLegacySecrets)
	}

	t.Run("a user write keeps the list", func(t *testing.T) {
		obj := settingsObject(map[string]any{"url": "https://a.example"}, nil, nil)
		obj.Spec.Enabled = false
		require.NoError(t, admit(user, b, settingsAttributes(obj, stored(), "")))
		require.Equal(t, listed, obj.Annotations[pluginsettings.AnnoKeyLegacySecrets])

		same := stored()
		require.NoError(t, admit(user, b, settingsAttributes(same, stored(), "")), "sending the list back keeps it")
	})

	t.Run("a user may not change or clear the list", func(t *testing.T) {
		for name, value := range map[string]string{"changed": `["apiKey","other"]`, "cleared": ""} {
			obj := stored()
			obj.Annotations[pluginsettings.AnnoKeyLegacySecrets] = value
			forbidden(t, admit(user, b, settingsAttributes(obj, stored(), "")))
			require.Equal(t, value, obj.Annotations[pluginsettings.AnnoKeyLegacySecrets], name)
		}
	})

	t.Run("a user may not set the list", func(t *testing.T) {
		forbidden(t, admit(user, b, settingsAttributes(stored(), nil, "")))
		forbidden(t, admit(user, b, settingsAttributes(stored(), settingsObject(map[string]any{"url": "https://a.example"}, storedKey(), nil), "")))
	})

	t.Run("a user removing or replacing a listed secret drops it from the list", func(t *testing.T) {
		b := admissionBuilder(t, SchemaValidationOff)
		two := func() *apppluginV0.Settings {
			obj := stored()
			obj.Annotations[pluginsettings.AnnoKeyLegacySecrets] = `["apiKey","other"]`
			return obj
		}
		for name, tc := range map[string]struct {
			secure resource.InlineSecureValues
			want   string
		}{
			"removed":  {resource.InlineSecureValues{"apiKey": {Remove: true}}, `["other"]`},
			"replaced": {newKey("new"), `["other"]`},
			"both":     {resource.InlineSecureValues{"apiKey": {Remove: true}, "other": {Create: "x"}}, ""},
			"another":  {resource.InlineSecureValues{"unlisted": {Remove: true}}, `["apiKey","other"]`},
		} {
			for _, sendsList := range []bool{true, false} {
				obj := two()
				if !sendsList {
					obj.Annotations = nil
				}
				obj.Secure = tc.secure
				require.NoError(t, admit(user, b, settingsAttributes(obj, two(), "")), name)
				got, ok := obj.Annotations[pluginsettings.AnnoKeyLegacySecrets]
				require.Equal(t, tc.want, got, name)
				require.Equal(t, tc.want != "", ok, "%s: an empty list is removed", name)
			}
		}
	})

	t.Run("a service may set the list", func(t *testing.T) {
		obj := stored()
		obj.Secure = newKey("k")
		require.NoError(t, admit(asService(), b, settingsAttributes(obj, nil, "")))
	})

	t.Run("the copy of the listed values clears it, and is only warned about", func(t *testing.T) {
		// Settings saved before the schema existed need not satisfy it.
		old := stored()
		old.Spec.JsonData.Object = map[string]any{"url": "not a uri"}
		obj := settingsObject(map[string]any{"url": "not a uri"}, newKey("from-sql"), nil)
		require.NoError(t, admit(asService(), b, settingsAttributes(obj, old, "")))
		require.Empty(t, obj.Annotations[pluginsettings.AnnoKeyLegacySecrets])

		other := settingsObject(map[string]any{"url": "not a uri"}, newKey("from-sql"), map[string]string{pluginsettings.AnnoKeyLegacySecrets: listed})
		require.Error(t, admit(asService(), b, settingsAttributes(other, old, "")), "a service write that keeps the list is held to the schema")
	})
}
