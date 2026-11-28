package appsettings

import (
	"context"
	"fmt"
	"maps"
	"reflect"
	"slices"
	"strings"

	claims "github.com/grafana/authlib/types"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime/schema"
	"k8s.io/apimachinery/pkg/util/validation/field"
	"k8s.io/apiserver/pkg/admission"
	"k8s.io/apiserver/pkg/warning"

	"github.com/grafana/grafana-app-sdk/resource"
	"github.com/grafana/grafana-plugin-sdk-go/experimental/pluginschema"
	"github.com/grafana/grafana/pkg/apimachinery/identity"
	"github.com/grafana/grafana/pkg/apimachinery/utils"
	apppluginV0 "github.com/grafana/grafana/pkg/apis/appplugin/v0alpha1"
	"github.com/grafana/grafana/pkg/services/apiserver/builder"
	"github.com/grafana/grafana/pkg/services/pluginsintegration/pluginsettings"
	"github.com/grafana/grafana/pkg/services/pluginsintegration/settingsschema"
	"github.com/grafana/grafana/pkg/storage/legacysql/dualwrite"
)

var (
	_ builder.APIGroupMutation   = (*Builder)(nil)
	_ builder.APIGroupValidation = (*Builder)(nil)
)

// Schema validation modes, as [plugins] settings_schema_validation sets them.
const (
	SchemaValidationOff     = "off"
	SchemaValidationWarn    = "warn"
	SchemaValidationEnforce = "enforce"
)

// maxSchemaProblems bounds the causes of a rejected write and the warnings of an accepted one.
const maxSchemaProblems = 50

// annotations only a manager write may set or change.
var managerAnnotations = []string{
	utils.AnnoKeyManagerKind,
	utils.AnnoKeyManagerIdentity,
	utils.AnnoKeyManagerAllowsEdits,
	settingsschema.AnnoKeyManagedKeys,
	settingsschema.AnnoKeyManagedSecrets,
}

// Mutate implements [builder.APIGroupMutation]. It applies the ownership of
// managed keys: a write by someone other than the manager that changes a
// cloud-optional key takes it over, and a manager write leaves alone the
// cloud-optional keys the users took over.
func (b *Builder) Mutate(ctx context.Context, a admission.Attributes, _ admission.ObjectInterfaces) error {
	w, err := b.settingsWrite(ctx, a)
	if w == nil || err != nil {
		return err
	}
	if !w.service {
		w.keepLegacySecrets()
	}
	// Ownership is recorded on the stored object: on create there is none to keep.
	if w.old == nil || w.storedManager() == "" {
		return nil
	}
	if w.manager {
		w.keepUserOwnedKeys()
	} else {
		w.restoreManagerAnnotations()
	}
	return nil
}

// Validate implements [builder.APIGroupValidation]. It refuses writes that
// change what a manager locked, and checks the settings against the plugin's
// settings schema as the validation mode says.
func (b *Builder) Validate(ctx context.Context, a admission.Attributes, _ admission.ObjectInterfaces) error {
	w, err := b.settingsWrite(ctx, a)
	if w == nil || err != nil {
		return err
	}
	if err := w.checkLegacySecrets(); err != nil {
		return err
	}
	if err := w.checkLocks(); err != nil {
		return err
	}
	return b.validateSchema(ctx, w)
}

// settingsWrite is one create or update of the settings object, seen by admission.
type settingsWrite struct {
	gr  schema.GroupResource
	obj *apppluginV0.Settings
	old *apppluginV0.Settings // nil on create
	// manager is set for a write by the object's manager.
	manager bool
	// service is set for a write by Grafana itself, or another service.
	service  bool
	settings *pluginschema.Settings
}

// settingsWrite returns the write admission reviews, or nil when it reviews nothing.
func (b *Builder) settingsWrite(ctx context.Context, a admission.Attributes) (*settingsWrite, error) {
	if a.GetResource().Resource != apppluginV0.APP_RESOURCE_NAME || a.GetSubresource() != "" {
		return nil, nil
	}
	op := a.GetOperation()
	if op != admission.Create && op != admission.Update {
		return nil, nil
	}
	// The dual writer copies a write the legacy store already accepted; the
	// copy must not be refused, or changed, against a stale unified object.
	if dualwrite.IsMirroredUpdate(ctx) {
		return nil, nil
	}
	obj, ok := a.GetObject().(*apppluginV0.Settings)
	if !ok {
		return nil, apierrors.NewBadRequest(fmt.Sprintf("expected Settings, got %T", a.GetObject()))
	}
	w := &settingsWrite{
		gr:  schema.GroupResource{Group: b.group, Resource: apppluginV0.APP_RESOURCE_NAME},
		obj: obj,
		// An unusable schema annotates no key: every managed key is locked.
		settings: b.validator().Settings(),
	}
	if op == admission.Update && a.GetOldObject() != nil {
		old, ok := a.GetOldObject().(*apppluginV0.Settings)
		if !ok {
			return nil, apierrors.NewBadRequest(fmt.Sprintf("expected stored Settings, got %T", a.GetOldObject()))
		}
		w.old = old
	}
	w.manager = w.isManagerWrite(ctx, fieldManager(a))
	if requester, err := identity.GetRequester(ctx); err == nil {
		w.service = requester.IsIdentityType(claims.TypeAccessPolicy)
	}
	return w, nil
}

func (b *Builder) settingsSchema() *pluginschema.Settings {
	if s := b.schemas[definitionSettingsVersion]; s != nil {
		return s.SettingsSchema
	}
	return nil
}

// definitionSettingsVersion is the plugin schema version that describes the settings API.
const definitionSettingsVersion = apppluginV0.VERSION

func fieldManager(a admission.Attributes) string {
	switch opts := a.GetOperationOptions().(type) {
	case *metav1.CreateOptions:
		return opts.FieldManager
	case *metav1.UpdateOptions:
		return opts.FieldManager
	case *metav1.PatchOptions:
		return opts.FieldManager
	}
	return ""
}

func (w *settingsWrite) storedAnnotation(key string) string {
	if w.old == nil {
		return ""
	}
	return w.old.GetAnnotations()[key]
}

// storedManager is the manager kind of the stored object.
func (w *settingsWrite) storedManager() string {
	return w.storedAnnotation(utils.AnnoKeyManagerKind)
}

// managerID is the manager the write is held to: the stored one, or the one a
// write sets on an object that has none.
func (w *settingsWrite) managerID() string {
	if w.storedManager() != "" {
		return w.storedAnnotation(utils.AnnoKeyManagerIdentity)
	}
	if w.obj.GetAnnotations()[utils.AnnoKeyManagerKind] != "" {
		return w.obj.GetAnnotations()[utils.AnnoKeyManagerIdentity]
	}
	return ""
}

// isManagerWrite reports whether the write is the manager's: it names the
// manager as its field manager, and comes from a service or a Grafana server
// admin. Anyone can name a field manager, so the identity is what is trusted.
func (w *settingsWrite) isManagerWrite(ctx context.Context, fieldManager string) bool {
	id := w.managerID()
	if id == "" || fieldManager != id {
		return false
	}
	requester, err := identity.GetRequester(ctx)
	if err != nil {
		return false
	}
	return requester.IsIdentityType(claims.TypeAccessPolicy) || requester.GetIsGrafanaAdmin()
}

// legacySecretsLeft is the list of secure values left in SQL that a write by
// other than a service leaves: the stored one, without the keys the write
// removes or replaces, whose SQL values must no longer be read or copied.
// It is "" when none are left.
func (w *settingsWrite) legacySecretsLeft() string {
	stored := w.storedAnnotation(pluginsettings.AnnoKeyLegacySecrets)
	if stored == "" {
		return ""
	}
	listed := settingsschema.ParseManagedKeys(stored)
	left := slices.DeleteFunc(slices.Clone(listed), func(key string) bool {
		v, ok := w.obj.Secure[key]
		return ok && (v.Remove || !v.Create.IsZero())
	})
	switch {
	case len(left) == len(listed):
		return stored
	case len(left) == 0:
		return ""
	}
	return settingsschema.FormatManagedKeys(left)
}

// keepLegacySecrets keeps the list of secure values the migration left in
// SQL on a write that leaves it out or sends it back, less the keys the
// write removes or replaces: only Grafana copies the others and clears it.
func (w *settingsWrite) keepLegacySecrets() {
	stored := w.storedAnnotation(pluginsettings.AnnoKeyLegacySecrets)
	if stored == "" {
		return
	}
	annotations := w.obj.GetAnnotations()
	if sent, ok := annotations[pluginsettings.AnnoKeyLegacySecrets]; ok && sent != stored {
		return // refused by checkLegacySecrets
	}
	if annotations == nil {
		annotations = map[string]string{}
	}
	if left := w.legacySecretsLeft(); left != "" {
		annotations[pluginsettings.AnnoKeyLegacySecrets] = left
	} else {
		delete(annotations, pluginsettings.AnnoKeyLegacySecrets)
	}
	w.obj.SetAnnotations(annotations)
}

// checkLegacySecrets refuses a write by other than a service that sets or
// changes the list of secure values left in SQL, other than by removing or
// replacing a listed value: Grafana reads the listed keys from SQL until it
// has copied them, so a user could otherwise expose a cleared value again,
// or hide one.
func (w *settingsWrite) checkLegacySecrets() error {
	if w.service || w.obj.GetAnnotations()[pluginsettings.AnnoKeyLegacySecrets] == w.legacySecretsLeft() {
		return nil
	}
	return w.forbidden("only Grafana may set or change " + pluginsettings.AnnoKeyLegacySecrets)
}

// copiesLegacySecrets reports whether the write is Grafana copying the
// secure values the migration left in SQL, which clears their list.
func (w *settingsWrite) copiesLegacySecrets() bool {
	return w.service && w.storedAnnotation(pluginsettings.AnnoKeyLegacySecrets) != "" &&
		w.obj.GetAnnotations()[pluginsettings.AnnoKeyLegacySecrets] == ""
}

func jsonDataOf(s *apppluginV0.Settings) map[string]any {
	if s == nil {
		return nil
	}
	return s.Spec.JsonData.Object
}

func keyChanged(before, after map[string]any, key string) bool {
	b, hadBefore := before[key]
	a, hasAfter := after[key]
	return hadBefore != hasAfter || !reflect.DeepEqual(a, b)
}

// takenOver returns the stored managed keys a write by someone other than
// the manager takes over: the cloud-optional ones it changes.
func (w *settingsWrite) takenOver() []string {
	var out []string
	before, after := jsonDataOf(w.old), jsonDataOf(w.obj)
	for _, key := range settingsschema.ParseManagedKeys(w.storedAnnotation(settingsschema.AnnoKeyManagedKeys)) {
		if settingsschema.ManagedPolicy(w.settings, key) == settingsschema.ManagedCloudOptional && keyChanged(before, after, key) {
			out = append(out, key)
		}
	}
	return out
}

// expectedManagerAnnotations are the manager annotations a write by someone
// other than the manager leaves: the stored ones, without the keys it takes over.
func (w *settingsWrite) expectedManagerAnnotations() map[string]string {
	out := map[string]string{}
	for _, key := range managerAnnotations {
		if v := w.storedAnnotation(key); v != "" {
			out[key] = v
		}
	}
	if taken := w.takenOver(); len(taken) > 0 {
		keys := slices.DeleteFunc(settingsschema.ParseManagedKeys(out[settingsschema.AnnoKeyManagedKeys]),
			func(k string) bool { return slices.Contains(taken, k) })
		out[settingsschema.AnnoKeyManagedKeys] = settingsschema.FormatManagedKeys(keys)
	}
	return out
}

// restoreManagerAnnotations fills in, for a write by someone other than the
// manager, the manager annotations the write leaves out or sends back
// unchanged, and records the keys it takes over. A client that replaces the
// object without its annotations does not mean to remove the manager.
func (w *settingsWrite) restoreManagerAnnotations() {
	expected := w.expectedManagerAnnotations()
	annotations := w.obj.GetAnnotations()
	if annotations == nil {
		annotations = map[string]string{}
	}
	for _, key := range managerAnnotations {
		sent, ok := annotations[key]
		switch {
		case !ok:
			if v, has := expected[key]; has {
				annotations[key] = v
			}
		case key == settingsschema.AnnoKeyManagedKeys && sameKeys(sent, w.storedAnnotation(key)):
			annotations[key] = expected[key]
		}
	}
	w.obj.SetAnnotations(annotations)
}

// keepUserOwnedKeys keeps, on a manager write, the stored value of each
// cloud-optional key a user took over, and leaves it out of managed-keys.
func (w *settingsWrite) keepUserOwnedKeys() {
	stored := jsonDataOf(w.old)
	managed := settingsschema.ParseManagedKeys(w.storedAnnotation(settingsschema.AnnoKeyManagedKeys))
	var owned []string
	for key := range stored {
		if !slices.Contains(managed, key) && settingsschema.ManagedPolicy(w.settings, key) == settingsschema.ManagedCloudOptional {
			owned = append(owned, key)
		}
	}
	if len(owned) == 0 {
		return
	}
	jsonData := maps.Clone(jsonDataOf(w.obj))
	if jsonData == nil {
		jsonData = map[string]any{}
	}
	for _, key := range owned {
		jsonData[key] = stored[key]
	}
	w.obj.Spec.JsonData.Object = jsonData

	annotations := w.obj.GetAnnotations()
	if sent, ok := annotations[settingsschema.AnnoKeyManagedKeys]; ok {
		keys := slices.DeleteFunc(settingsschema.ParseManagedKeys(sent), func(k string) bool { return slices.Contains(owned, k) })
		annotations[settingsschema.AnnoKeyManagedKeys] = settingsschema.FormatManagedKeys(keys)
		w.obj.SetAnnotations(annotations)
	}
}

func sameKeys(a, b string) bool {
	return slices.Equal(settingsschema.ParseManagedKeys(a), settingsschema.ParseManagedKeys(b))
}

// checkLocks refuses a write by someone other than the manager that changes
// the manager annotations, a locked key or a managed secret.
func (w *settingsWrite) checkLocks() error {
	if err := w.checkManagerChange(); err != nil {
		return err
	}
	if w.manager {
		return nil
	}
	if w.storedManager() == "" {
		// Nothing is managed yet: only a manager may make it so.
		for _, key := range managerAnnotations {
			if w.obj.GetAnnotations()[key] != "" {
				return w.forbidden("only the manager may set " + key)
			}
		}
		return nil
	}

	expected := w.expectedManagerAnnotations()
	sent := w.obj.GetAnnotations()
	for _, key := range managerAnnotations {
		same := sent[key] == expected[key]
		if key == settingsschema.AnnoKeyManagedKeys || key == settingsschema.AnnoKeyManagedSecrets {
			same = sameKeys(sent[key], expected[key])
		}
		if !same {
			return w.forbidden("only the manager may change " + key)
		}
	}
	if w.storedAnnotation(utils.AnnoKeyManagerAllowsEdits) == "true" {
		return nil
	}

	var locked []string
	before, after := jsonDataOf(w.old), jsonDataOf(w.obj)
	for _, key := range settingsschema.ParseManagedKeys(w.storedAnnotation(settingsschema.AnnoKeyManagedKeys)) {
		if settingsschema.ManagedPolicy(w.settings, key) == settingsschema.ManagedCloud && keyChanged(before, after, key) {
			locked = append(locked, "spec.jsonData."+key)
		}
	}
	for _, key := range settingsschema.ParseManagedKeys(w.storedAnnotation(settingsschema.AnnoKeyManagedSecrets)) {
		if secretChanged(w.old.Secure, w.obj.Secure, key) {
			locked = append(locked, "secure."+key)
		}
	}
	if len(locked) > 0 {
		return w.lockedFields(locked)
	}
	return nil
}

// settingsManagerKinds are the manager kinds that may manage plugin settings:
// those unified storage lets a writer other than the provisioning service
// set. A repository's objects are written by provisioning, and the classic
// kinds belong to the resources they were made for.
var settingsManagerKinds = []utils.ManagerKind{
	utils.ManagerKindFileProvisioning,
	utils.ManagerKindPlugin,
	utils.ManagerKindTerraform,
	utils.ManagerKindKubectl,
	utils.ManagerKindGrafana,
}

// checkManagerChange refuses, for any writer, a manager kind plugin settings
// cannot have, and a change of the stored manager. As in unified storage, a
// manager is replaced by removing it first, then setting the new one.
func (w *settingsWrite) checkManagerChange() error {
	kind := w.obj.GetAnnotations()[utils.AnnoKeyManagerKind]
	if kind == "" {
		return nil
	}
	if !slices.Contains(settingsManagerKinds, utils.ParseManagerKindString(kind)) {
		return w.forbidden(fmt.Sprintf("%s %q can not manage plugin settings", utils.AnnoKeyManagerKind, kind))
	}
	stored := w.storedManager()
	if stored == "" {
		return nil
	}
	for _, key := range []string{utils.AnnoKeyManagerKind, utils.AnnoKeyManagerIdentity} {
		if w.obj.GetAnnotations()[key] != w.storedAnnotation(key) {
			return w.forbidden(key + " of plugin settings can not be changed; remove the manager first, then set the new one")
		}
	}
	return nil
}

func (w *settingsWrite) forbidden(reason string) error {
	return apierrors.NewForbidden(w.gr, w.obj.GetName(), fmt.Errorf("%s", reason))
}

// lockedFields refuses a write that changes fields a manager locked, naming
// each in a cause so a form can mark the field, never with its value.
func (w *settingsWrite) lockedFields(fields []string) error {
	managedBy := fmt.Sprintf("Managed by %s (%s)", w.storedManager(), w.storedAnnotation(utils.AnnoKeyManagerIdentity))
	err := apierrors.NewForbidden(w.gr, w.obj.GetName(), fmt.Errorf("%s: %s", strings.Join(fields, ", "), managedBy))
	for _, f := range fields {
		err.ErrStatus.Details.Causes = append(err.ErrStatus.Details.Causes, metav1.StatusCause{
			Type: metav1.CauseType(field.ErrorTypeForbidden), Field: f, Message: managedBy,
		})
	}
	return err
}

// secretChanged reports whether a write changes a secure value. One it does
// not name is kept, as is one it names as stored.
func secretChanged(stored, sent resource.InlineSecureValues, key string) bool {
	v, ok := sent[key]
	if !ok {
		return false
	}
	return !v.Create.IsZero() || v.Remove || v.Name != stored[key].Name
}

// secretState is what the write does to the secure values once storage
// applies it: a value it does not name is kept.
func (w *settingsWrite) secretState() settingsschema.SecretState {
	var stored resource.InlineSecureValues
	if w.old != nil {
		stored = w.old.Secure
	}
	state := settingsschema.SecretState{Sent: map[string]string{}, Set: map[string]bool{}}
	for key, v := range stored {
		if v.Name != "" {
			state.Set[key] = true
		}
	}
	for key, v := range w.obj.Secure {
		if !secretChanged(stored, w.obj.Secure, key) {
			continue
		}
		state.Sent[key] = string(v.Create)
		state.Set[key] = !v.Remove && (!v.Create.IsZero() || v.Name != "")
	}
	return state
}

// settingsChanged reports whether the write changes jsonData or a secure
// value. One that does not, such as enabling the plugin, is not held to the
// schema: it has nothing of its own to check.
func (w *settingsWrite) settingsChanged() bool {
	if !reflect.DeepEqual(jsonDataOrEmpty(w.obj), jsonDataOrEmpty(w.old)) {
		return true
	}
	return len(w.secretState().Sent) > 0
}

func jsonDataOrEmpty(s *apppluginV0.Settings) map[string]any {
	if d := jsonDataOf(s); len(d) > 0 {
		return d
	}
	return map[string]any{}
}

func (b *Builder) validator() *settingsschema.Validator {
	b.validatorOnce.Do(func() {
		settings := b.settingsSchema()
		// The plugin loader does not apply the guards the schema file gets
		// when it is read directly; a schema they refuse is not used.
		if err := settingsschema.Check(settings); err != nil {
			logger.Warn("plugin settings are not validated: unusable settings schema", "plugin", b.group, "error", err)
			return
		}
		v, err := settingsschema.NewValidator(settings)
		if err != nil {
			logger.Warn("plugin settings are not validated: unusable settings schema", "plugin", b.group, "error", err)
		}
		b.settingsValidator = v
	})
	return b.settingsValidator
}

func (b *Builder) validateSchema(ctx context.Context, w *settingsWrite) error {
	mode := b.opts.SchemaValidation
	// A manager write, such as provisioning at startup, is only warned about:
	// a plugin upgrade that tightens its schema must not stop Grafana booting.
	// Nor is the copy of migrated secure values: it keeps settings as they were.
	if (w.manager || w.copiesLegacySecrets()) && mode == SchemaValidationEnforce {
		mode = SchemaValidationWarn
	}
	if mode == SchemaValidationOff || !w.settingsChanged() {
		return nil
	}
	v := b.validator()
	if v == nil {
		return nil
	}
	problems := v.Validate(jsonDataOf(w.obj), w.secretState())
	if len(problems) == 0 {
		return nil
	}
	extra := len(problems) - maxSchemaProblems
	problems = problems[:min(len(problems), maxSchemaProblems)]

	if mode != SchemaValidationEnforce {
		summary := make([]string, 0, len(problems))
		for _, p := range problems {
			msg := apiField(p.Path) + " " + p.Message
			summary = append(summary, msg)
			warning.AddWarning(ctx, "", msg)
		}
		logger.Warn("Plugin settings do not match the plugin's schema", "plugin", b.group, "problems", strings.Join(summary, "; "))
		return nil
	}
	errs := make(field.ErrorList, 0, len(problems)+1)
	for _, p := range problems {
		if p.Message == "is required" {
			errs = append(errs, field.Required(field.NewPath(apiField(p.Path)), ""))
			continue
		}
		// The value is left out of the cause: it can be a secret.
		errs = append(errs, field.Invalid(field.NewPath(apiField(p.Path)), field.OmitValueType{}, p.Message))
	}
	if extra > 0 {
		errs = append(errs, field.TooMany(field.NewPath("spec"), extra+maxSchemaProblems, maxSchemaProblems))
	}
	return apierrors.NewInvalid(schema.GroupKind{Group: b.group, Kind: "Settings"}, w.obj.GetName(), errs)
}

// apiField is the field of the settings object a validator path names.
func apiField(path string) string {
	if rest, ok := strings.CutPrefix(path, "jsonData"); ok {
		return "spec.jsonData" + rest
	}
	return path
}
