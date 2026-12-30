package provisioning

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"slices"

	"github.com/grafana/grafana/pkg/infra/log"
	"github.com/grafana/grafana/pkg/services/ngalert/models"
	"github.com/grafana/grafana/pkg/services/ngalert/notifier/legacy_storage"
	v1 "github.com/grafana/grafana/pkg/services/ngalert/notifier/legacy_storage/v1"
	notifymerge "github.com/grafana/grafana/pkg/services/ngalert/notifier/merge"
	"github.com/grafana/grafana/pkg/services/ngalert/provisioning/validation"
	"github.com/grafana/grafana/pkg/util"
)

type externalURLCheckMode int

const (
	// externalURLCheckOff is the default: templates are not checked.
	externalURLCheckOff externalURLCheckMode = iota
	// externalURLCheckOnChange rejects only new templates and templates whose content changed.
	externalURLCheckOnChange
	// externalURLCheckAll rejects every template that appends a '/'-prefixed path to ExternalURL.
	externalURLCheckAll
)

// ExternalURLRenderer renders the template named name with the templates of the revision being saved as context
// and returns the messages of the double-slash warnings found in its output after ExternalURL. tmpls holds
// every template of that revision, including the one being saved.
type ExternalURLRenderer func(ctx context.Context, orgID int64, name string, tmpls []v1.TemplateGroup) ([]string, error)

type TemplateService struct {
	configStore     alertmanagerConfigStore
	provenanceStore ProvisioningStore
	xact            TransactionManager
	log             log.Logger
	validator       validation.ProvenanceStatusTransitionValidator
	limitsProvider  LimitsProvider
	includeImported bool

	externalURLCheck    externalURLCheckMode
	externalURLRenderer ExternalURLRenderer
}

func NewTemplateService(config alertmanagerConfigStore, prov ProvisioningStore, xact TransactionManager, log log.Logger, validator validation.ProvenanceStatusTransitionValidator) *TemplateService {
	return &TemplateService{
		configStore:     config,
		provenanceStore: prov,
		xact:            xact,
		validator:       validator,
		log:             log,
		includeImported: false,
	}
}

func (t *TemplateService) WithIncludeImported() *TemplateService {
	return &TemplateService{
		configStore:     t.configStore,
		provenanceStore: t.provenanceStore,
		xact:            t.xact,
		validator:       t.validator,
		log:             t.log,
		limitsProvider:  t.limitsProvider,
		includeImported: true,

		externalURLCheck:    t.externalURLCheck,
		externalURLRenderer: t.externalURLRenderer,
	}
}

// WithLimitsProvider returns a new TemplateService with the given limits provider.
// This is used for remote alertmanager mode to validate template limits before creation/update.
func (t *TemplateService) WithLimitsProvider(limits LimitsProvider) *TemplateService {
	return &TemplateService{
		configStore:     t.configStore,
		provenanceStore: t.provenanceStore,
		xact:            t.xact,
		validator:       t.validator,
		log:             t.log,
		limitsProvider:  limits,
		includeImported: t.includeImported,

		externalURLCheck:    t.externalURLCheck,
		externalURLRenderer: t.externalURLRenderer,
	}
}

// WithExternalURLCheck returns a new TemplateService that rejects templates appending
// a '/'-prefixed path to ExternalURL.
func (t *TemplateService) WithExternalURLCheck() *TemplateService {
	return t.withExternalURLCheck(externalURLCheckAll)
}

// WithExternalURLCheckOnChange returns a new TemplateService that rejects such templates only
// when they are new or their content changed, so re-applying an unchanged one still succeeds.
func (t *TemplateService) WithExternalURLCheckOnChange() *TemplateService {
	return t.withExternalURLCheck(externalURLCheckOnChange)
}

// WithExternalURLRenderer returns a new TemplateService that, in addition to the static check, renders
// the template and rejects it when the output has a double slash after ExternalURL.
// This catches cases the static check cannot see, such as {{ template "base" . }}/path.
func (t *TemplateService) WithExternalURLRenderer(r ExternalURLRenderer) *TemplateService {
	c := *t
	c.externalURLRenderer = r
	return &c
}

func (t *TemplateService) withExternalURLCheck(mode externalURLCheckMode) *TemplateService {
	return &TemplateService{
		configStore:     t.configStore,
		provenanceStore: t.provenanceStore,
		xact:            t.xact,
		validator:       t.validator,
		log:             t.log,
		limitsProvider:  t.limitsProvider,
		includeImported: t.includeImported,

		externalURLCheck:    mode,
		externalURLRenderer: t.externalURLRenderer,
	}
}

func (t *TemplateService) GetTemplates(ctx context.Context, orgID int64) ([]v1.TemplateGroup, error) {
	revision, err := t.configStore.Get(ctx, orgID)
	if err != nil {
		return nil, err
	}

	allTemplates := revision.Config.Templates
	var importedUIDs []v1.ResourceUID

	if t.includeImported && len(revision.Config.ExtraConfigs) > 0 && len(revision.Config.ExtraConfigs[0].TemplateFiles) > 0 {
		extraCfg := revision.Config.ExtraConfigs[0]
		var mergeErr error
		allTemplates, _, importedUIDs, mergeErr = notifymerge.MergeTemplates(revision.Config.Templates, extraCfg.TemplateFiles, extraCfg.Identifier)
		if mergeErr != nil {
			return nil, mergeErr
		}
	}

	visibleTemplates := make([]v1.TemplateGroup, 0, len(allTemplates))
	for _, tmpl := range allTemplates {
		if !t.includeImported && tmpl.Kind == v1.TemplateKindMimir {
			continue
		}
		visibleTemplates = append(visibleTemplates, tmpl)
	}
	if len(visibleTemplates) == 0 {
		return nil, nil
	}

	managers, err := t.provenanceStore.GetAllManagerProperties(ctx, orgID, (&v1.TemplateGroup{}).ResourceType())
	if err != nil {
		return nil, err
	}

	imported := make(map[v1.ResourceUID]struct{}, len(importedUIDs))
	for _, uid := range importedUIDs {
		imported[uid] = struct{}{}
	}

	templates := make([]v1.TemplateGroup, 0, len(visibleTemplates))
	for _, tmpl := range visibleTemplates {
		if _, isImported := imported[tmpl.UID]; isImported {
			// Imported templates are not tracked in the provisioning store and may share a title
			// with a Grafana template, so they must not pick up its record.
			tmpl.SetImported()
		} else {
			tmpl.Manager = managers[tmpl.ResourceID()]
		}
		templates = append(templates, tmpl)
	}

	// Sort templates by kind then name.
	return slices.SortedFunc(slices.Values(templates), func(a v1.TemplateGroup, b v1.TemplateGroup) int {
		return cmp.Or(
			cmp.Compare(a.Kind, b.Kind),
			cmp.Compare(a.Title, b.Title),
		)
	}), nil
}

func (t *TemplateService) GetTemplate(ctx context.Context, orgID int64, nameOrUid string) (v1.TemplateGroup, error) {
	revision, err := t.configStore.Get(ctx, orgID)
	if err != nil {
		return v1.TemplateGroup{}, err
	}
	result, found, err := t.getTemplateByName(ctx, revision, orgID, nameOrUid)
	if err != nil {
		return v1.TemplateGroup{}, err
	}
	if found {
		return result, nil
	}
	result, found, err = t.getTemplateByUID(ctx, revision, orgID, nameOrUid)
	if err != nil {
		return v1.TemplateGroup{}, err
	}
	if found {
		return result, nil
	}
	return v1.TemplateGroup{}, ErrTemplateNotFound.Errorf("")
}

// GetTemplateByUID returns the template with the given UID. Unlike GetTemplate, a template with that title is not
// taken for it.
func (t *TemplateService) GetTemplateByUID(ctx context.Context, orgID int64, uid string) (v1.TemplateGroup, error) {
	revision, err := t.configStore.Get(ctx, orgID)
	if err != nil {
		return v1.TemplateGroup{}, err
	}
	result, found, err := t.getTemplateByUID(ctx, revision, orgID, uid)
	if err != nil {
		return v1.TemplateGroup{}, err
	}
	if !found {
		return v1.TemplateGroup{}, ErrTemplateNotFound.Errorf("")
	}
	return result, nil
}

// UpsertTemplate is used by the legacy provisioning API and matches by Name/Title only as the legacy provisioning API
// does not support UIDs.
func (t *TemplateService) UpsertTemplate(ctx context.Context, orgID int64, tmpl v1.TemplateGroup) (v1.TemplateGroup, error) {
	err := tmpl.Validate()
	if err != nil {
		return v1.TemplateGroup{}, MakeErrTemplateInvalid(err)
	}

	revision, err := t.configStore.Get(ctx, orgID)
	if err != nil {
		return v1.TemplateGroup{}, err
	}

	// Find the UID for the template with the given Title.
	existing, found, err := t.getTemplateByName(ctx, revision, orgID, tmpl.Title)
	if err != nil {
		return v1.TemplateGroup{}, err
	}

	if found {
		// Update the existing template.
		tmpl.UID = existing.UID
		return t.updateTemplate(ctx, revision, orgID, tmpl)
	}

	// If template was not found, this is assumed to be a create operation except for two cases:
	// - If a ResourceVersion is provided: we should assume that this was meant to be a conditional update operation.
	// - If UID is provided: the only caller of this method is the legacy provisioning API, which doesn't support
	// custom UIDs, so this was meant to be an update operation without a ResourceVersion.
	if tmpl.Version != "" || tmpl.UID != "" {
		return v1.TemplateGroup{}, ErrTemplateNotFound.Errorf("")
	}

	return t.createTemplate(ctx, revision, orgID, tmpl)
}

func (t *TemplateService) CreateTemplate(ctx context.Context, orgID int64, tmpl v1.TemplateGroup) (v1.TemplateGroup, error) {
	err := tmpl.Validate()
	if err != nil {
		return v1.TemplateGroup{}, MakeErrTemplateInvalid(err)
	}
	if tmpl.Kind == v1.TemplateKindMimir {
		return v1.TemplateGroup{}, MakeErrTemplateInvalid(errors.New("templates of kind 'Mimir' cannot be created"))
	}
	if err := t.validator(ctx, models.ProvenanceNone, tmpl.Provenance()); err != nil {
		return v1.TemplateGroup{}, err
	}

	revision, err := t.configStore.Get(ctx, orgID)
	if err != nil {
		return v1.TemplateGroup{}, err
	}
	return t.createTemplate(ctx, revision, orgID, tmpl)
}

func (t *TemplateService) createTemplate(ctx context.Context, revision *legacy_storage.ConfigRevision, orgID int64, tmpl v1.TemplateGroup) (v1.TemplateGroup, error) {
	if tmpl.Kind == v1.TemplateKindMimir {
		return v1.TemplateGroup{}, MakeErrTemplateInvalid(errors.New("templates of kind 'Mimir' cannot be created"))
	}
	if err := t.validateExternalURLJoin(ctx, orgID, revision, tmpl, nil); err != nil {
		return v1.TemplateGroup{}, err
	}

	if revision.Config.Templates == nil {
		revision.Config.Templates = make(map[v1.ResourceUID]v1.TemplateGroup)
	}

	if revision.HasTemplateWithTitle(tmpl.Title) {
		return v1.TemplateGroup{}, ErrTemplateExists.Errorf("")
	}

	if tmpl.UID != "" {
		if err := v1.ValidateTemplateUID(string(tmpl.UID)); err != nil {
			return v1.TemplateGroup{}, MakeErrTemplateInvalid(err)
		}
	} else {
		tmpl.UID = v1.ResourceUID(util.GenerateShortUID())
	}
	if _, ok := revision.Config.Templates[tmpl.UID]; ok {
		return v1.TemplateGroup{}, MakeErrTemplateUidExists(string(tmpl.UID))
	}

	// Validate template limits before creating (check both count and size)
	if err := t.validateTemplateLimits(ctx, len(revision.Config.Templates), len(tmpl.Content), true); err != nil {
		return v1.TemplateGroup{}, err
	}

	created := revision.SetTemplate(tmpl)
	err := t.xact.InTransaction(ctx, func(ctx context.Context) error {
		if err := t.configStore.Save(ctx, revision, orgID); err != nil {
			return err
		}
		return t.provenanceStore.SetManagerProperties(ctx, &created, orgID, created.Manager)
	})
	if err != nil {
		return v1.TemplateGroup{}, err
	}

	return created, nil
}

func (t *TemplateService) UpdateTemplate(ctx context.Context, orgID int64, tmpl v1.TemplateGroup) (v1.TemplateGroup, error) {
	err := tmpl.Validate()
	if err != nil {
		return v1.TemplateGroup{}, MakeErrTemplateInvalid(err)
	}

	revision, err := t.configStore.Get(ctx, orgID)
	if err != nil {
		return v1.TemplateGroup{}, err
	}
	return t.updateTemplate(ctx, revision, orgID, tmpl)
}

func (t *TemplateService) updateTemplate(ctx context.Context, revision *legacy_storage.ConfigRevision, orgID int64, tmpl v1.TemplateGroup) (v1.TemplateGroup, error) {
	if revision.Config.Templates == nil {
		revision.Config.Templates = make(map[v1.ResourceUID]v1.TemplateGroup)
	}

	existing, found, err := t.getTemplateByUID(ctx, revision, orgID, string(tmpl.UID))
	if err != nil {
		return v1.TemplateGroup{}, err
	}
	if !found {
		return v1.TemplateGroup{}, ErrTemplateNotFound.Errorf("")
	}
	if err := t.validateExternalURLJoin(ctx, orgID, revision, tmpl, &existing); err != nil {
		return v1.TemplateGroup{}, err
	}

	if existing.Title != tmpl.Title { // if template is renamed, check if this name is already taken
		if revision.HasTemplateWithTitle(tmpl.Title) {
			// return error if template is being renamed to one that already exists
			return v1.TemplateGroup{}, ErrTemplateExists.Errorf("")
		}
	}
	if existing.Kind != tmpl.Kind {
		return v1.TemplateGroup{}, MakeErrTemplateInvalid(errors.New("cannot change template kind"))
	}
	if existing.Provenance() == models.ProvenanceConvertedPrometheus {
		return v1.TemplateGroup{}, makeErrTemplateOrigin(existing, "update")
	}
	if err := t.validator(ctx, existing.Provenance(), tmpl.Provenance()); err != nil {
		return v1.TemplateGroup{}, err
	}

	err = t.checkOptimisticConcurrency(existing, tmpl.Provenance(), tmpl.Version, "update")
	if err != nil {
		return v1.TemplateGroup{}, err
	}

	// Validate size limits before updating (count validation not needed for updates)
	if err := t.validateTemplateLimits(ctx, 0, len(tmpl.Content), false); err != nil {
		return v1.TemplateGroup{}, err
	}

	tmpl.Manager = models.PreserveStoredManager(existing.Manager, tmpl.Manager)
	updated := revision.SetTemplate(tmpl)

	err = t.xact.InTransaction(ctx, func(ctx context.Context) error {
		if existing.Title != updated.Title { // The template keeps its UID, so only the provenance, which is keyed by the title, is removed.
			err := t.provenanceStore.DeleteProvenance(ctx, &existing, orgID)
			if err != nil {
				return err
			}
		}

		if err := t.configStore.Save(ctx, revision, orgID); err != nil {
			return err
		}
		return t.provenanceStore.SetManagerProperties(ctx, &updated, orgID, updated.Manager)
	})
	if err != nil {
		return v1.TemplateGroup{}, err
	}

	return updated, nil
}

// DeleteTemplate deletes the template with the given name, or if there is none, with the given UID.
func (t *TemplateService) DeleteTemplate(ctx context.Context, orgID int64, nameOrUid string, provenance models.Provenance, version string) error {
	return t.deleteTemplate(ctx, orgID, provenance, version, func(revision *legacy_storage.ConfigRevision) (v1.TemplateGroup, bool, error) {
		existing, found, err := t.getTemplateByName(ctx, revision, orgID, nameOrUid)
		if err != nil || found {
			return existing, found, err
		}
		return t.getTemplateByUID(ctx, revision, orgID, nameOrUid)
	})
}

// DeleteTemplateByUID deletes the template with the given UID. Unlike DeleteTemplate, a template with that title is
// not taken for it.
func (t *TemplateService) DeleteTemplateByUID(ctx context.Context, orgID int64, uid string, provenance models.Provenance, version string) error {
	return t.deleteTemplate(ctx, orgID, provenance, version, func(revision *legacy_storage.ConfigRevision) (v1.TemplateGroup, bool, error) {
		return t.getTemplateByUID(ctx, revision, orgID, uid)
	})
}

func (t *TemplateService) deleteTemplate(ctx context.Context, orgID int64, provenance models.Provenance, version string, find func(*legacy_storage.ConfigRevision) (v1.TemplateGroup, bool, error)) error {
	revision, err := t.configStore.Get(ctx, orgID)
	if err != nil {
		return err
	}
	existing, found, err := find(revision)
	if err != nil {
		return err
	}
	if !found {
		return nil
	}
	if existing.Provenance() == models.ProvenanceConvertedPrometheus {
		return makeErrTemplateOrigin(existing, "delete")
	}

	err = t.checkOptimisticConcurrency(existing, provenance, version, "delete")
	if err != nil {
		return err
	}

	if err = t.validator(ctx, existing.Provenance(), provenance); err != nil {
		return err
	}

	revision.DeleteTemplate(existing.UID)
	return t.xact.InTransaction(ctx, func(ctx context.Context) error {
		if err := t.configStore.Save(ctx, revision, orgID); err != nil {
			return err
		}
		return t.provenanceStore.DeleteProvenance(ctx, &existing, orgID)
	})
}

func (t *TemplateService) checkOptimisticConcurrency(existing v1.TemplateGroup, provenance models.Provenance, desiredVersion string, action string) error {
	if desiredVersion == "" {
		if provenance != models.ProvenanceFile {
			// if version is not specified and it's not a file provisioning, emit a log message to reflect that optimistic concurrency is disabled for this request
			t.log.Debug("ignoring optimistic concurrency check because version was not provided", "template", existing.Title, "operation", action)
		}
		return nil
	}
	currentVersion := v1.CalculateTemplateFingerprint(existing)
	if currentVersion != desiredVersion {
		return ErrVersionConflict.Errorf("provided version %s of template %s does not match current version %s", desiredVersion, existing.Title, currentVersion)
	}
	return nil
}

func (t *TemplateService) getTemplateByName(ctx context.Context, revision *legacy_storage.ConfigRevision, orgID int64, name string) (v1.TemplateGroup, bool, error) {
	existingContent, ok := revision.FindTemplate(v1.TemplateKindGrafana, name)
	if !ok {
		return v1.TemplateGroup{}, false, nil
	}
	if err := t.assignTemplateManager(ctx, orgID, &existingContent); err != nil {
		return v1.TemplateGroup{}, false, err
	}
	return existingContent, true, nil
}

func (t *TemplateService) assignTemplateManager(ctx context.Context, orgID int64, tmpl *v1.TemplateGroup) error {
	manager, err := t.provenanceStore.GetManagerProperties(ctx, tmpl, orgID)
	if err != nil {
		return err
	}
	tmpl.Manager = manager
	return nil
}

func (t *TemplateService) getTemplateByUID(ctx context.Context, revision *legacy_storage.ConfigRevision, orgID int64, uid string) (v1.TemplateGroup, bool, error) {
	if tmpl, ok := revision.Config.Templates[v1.ResourceUID(uid)]; ok {
		if !t.includeImported && tmpl.Kind == v1.TemplateKindMimir {
			return v1.TemplateGroup{}, false, nil
		}
		if err := t.assignTemplateManager(ctx, orgID, &tmpl); err != nil {
			return v1.TemplateGroup{}, false, err
		}
		return tmpl, true, nil
	}

	if t.includeImported && len(revision.Config.ExtraConfigs) > 0 {
		extraCfg := revision.Config.ExtraConfigs[0]
		// Merge imported template files with existing templates to compute UIDs and handle name conflicts.
		merged, _, _, err := notifymerge.MergeTemplates(revision.Config.Templates, extraCfg.TemplateFiles, extraCfg.Identifier)
		if err != nil {
			return v1.TemplateGroup{}, false, err
		}
		if tmpl, ok := merged[v1.ResourceUID(uid)]; ok {
			tmpl.SetImported()
			return tmpl, true, nil
		}
	}

	return v1.TemplateGroup{}, false, nil
}

// validateExternalURLJoin rejects templates that append a '/'-prefixed path to ExternalURL.
// existing is the stored template when updating, nil when creating.
func (t *TemplateService) validateExternalURLJoin(ctx context.Context, orgID int64, revision *legacy_storage.ConfigRevision, tmpl v1.TemplateGroup, existing *v1.TemplateGroup) error {
	switch {
	case t.externalURLCheck == externalURLCheckOff:
		return nil
	case t.externalURLCheck == externalURLCheckOnChange && existing != nil && existing.Content == tmpl.Content:
		return nil
	}
	if err := tmpl.ValidateExternalURLJoin(); err != nil {
		return MakeErrTemplateInvalid(err)
	}
	if t.externalURLRenderer == nil || tmpl.Kind == v1.TemplateKindMimir {
		return nil
	}
	// Render against the revision being saved, not the config the alertmanager last applied.
	tmpls := make([]v1.TemplateGroup, 0, len(revision.Config.Templates)+1)
	for _, other := range revision.Config.Templates {
		if other.Title == tmpl.Title || (existing != nil && other.UID == existing.UID) {
			continue
		}
		tmpls = append(tmpls, other)
	}
	tmpls = append(tmpls, tmpl)
	warnings, err := t.externalURLRenderer(ctx, orgID, tmpl.Title, tmpls)
	if err != nil {
		// Fail open: rendering problems are reported elsewhere.
		t.log.Warn("Failed to render template for the ExternalURL check", "template", tmpl.Title, "error", err)
		return nil
	}
	if len(warnings) > 0 {
		return MakeErrTemplateInvalid(fmt.Errorf("template %q: %s", tmpl.Title, warnings[0]))
	}
	return nil
}

// validateTemplateLimits checks if creating or updating a template would exceed configured limits.
// currentCount is the number of existing templates, templateSize is the size of the new template in bytes.
// checkCount indicates whether to validate the template count limit (should be true for create, false for update).
// Returns nil if limits are not configured, provider returns an error (fail-open), or the template is within limits.
func (t *TemplateService) validateTemplateLimits(ctx context.Context, currentCount int, templateSize int, checkCount bool) error {
	if t.limitsProvider == nil {
		return nil
	}

	limits, err := t.limitsProvider.GetLimits(ctx)
	if err != nil {
		t.log.Warn("Failed to fetch limits, skipping limit validation", "error", err)
		return nil
	}
	if limits == nil || limits.Templates == nil {
		return nil
	}

	// Check template count limit (0 means unlimited)
	if checkCount && limits.Templates.MaxTemplatesCount > 0 && currentCount >= limits.Templates.MaxTemplatesCount {
		return ErrTemplateLimitExceeded.Errorf("")
	}

	// Check template size limit (0 means unlimited)
	if limits.Templates.MaxTemplateSizeBytes > 0 && templateSize > limits.Templates.MaxTemplateSizeBytes {
		return ErrTemplateSizeExceeded.Errorf("")
	}

	return nil
}
