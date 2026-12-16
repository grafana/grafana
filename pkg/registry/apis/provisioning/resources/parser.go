package resources

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"path"
	"strings"

	"go.opentelemetry.io/otel/attribute"
	"go.yaml.in/yaml/v3"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/runtime/schema"
	"k8s.io/apimachinery/pkg/util/validation/field"
	"k8s.io/client-go/dynamic"

	dashboard "github.com/grafana/grafana/apps/dashboard/pkg/apis/dashboard/v0alpha1"
	folder "github.com/grafana/grafana/apps/folder/pkg/apis/folder/v1beta1"
	provisioning "github.com/grafana/grafana/apps/provisioning/pkg/apis/provisioning/v0alpha1"
	"github.com/grafana/grafana/apps/provisioning/pkg/repository"
	"github.com/grafana/grafana/apps/provisioning/pkg/safepath"
	"github.com/grafana/grafana/pkg/apimachinery/apis/common/v0alpha1"
	"github.com/grafana/grafana/pkg/apimachinery/identity"
	"github.com/grafana/grafana/pkg/apimachinery/utils"
	"github.com/grafana/grafana/pkg/apimachinery/validation"
	"github.com/grafana/grafana/pkg/infra/tracing"
	foldermodel "github.com/grafana/grafana/pkg/services/folder"
	"github.com/grafana/grafana/pkg/util"
)

// ParserFactory is a factory for creating parsers for a given repository
//
//go:generate mockery --name ParserFactory --structname MockParserFactory --inpackage --filename parser_factory_mock.go --with-expecter
type ParserFactory interface {
	GetParser(ctx context.Context, repo repository.Reader) (Parser, error)
}

// strictValidationExemptions lists the GroupVersionResources that receive
// FieldValidation=Ignore on apiserver writes instead of the default Strict.
//
// The exemption is version-specific on purpose: only the legacy v1 dashboard is
// exempt. Newer dashboard versions (v2*) must keep strict validation so their
// CUE schema is enforced by apiserver admission.
//
// FIXME: the dashboard exemption is temporary while we improve validation.
// New resources must be added here deliberately rather than relying on a
// hardcoded equality check.
var strictValidationExemptions = map[schema.GroupVersionResource]struct{}{
	DashboardResource: {},
}

// skipsStrictValidation reports whether the given GroupVersionResource is exempt
// from strict field validation and should be written with FieldValidation=Ignore.
func skipsStrictValidation(gvr schema.GroupVersionResource) bool {
	_, ok := strictValidationExemptions[gvr]
	return ok
}

// Parser is a parser for a given repository
//
//go:generate mockery --name Parser --structname MockParser --inpackage --filename parser_mock.go --with-expecter
type Parser interface {
	Parse(ctx context.Context, info *repository.FileInfo) (parsed *ParsedResource, err error)
}

type parserFactory struct {
	ClientFactory ClientFactory
}

func NewParserFactory(clientFactory ClientFactory) ParserFactory {
	return &parserFactory{clientFactory}
}

func (f *parserFactory) GetParser(ctx context.Context, repo repository.Reader) (Parser, error) {
	config := repo.Config()

	clients, err := f.ClientFactory.Clients(ctx, config.GetNamespace())
	if err != nil {
		return nil, err
	}

	urls, _ := repo.(repository.RepositoryWithURLs)
	return &parser{
		fileProvisioned: fileProvisioned(config),
		defaultOrg:      config.Annotations[AnnoKeyBootstrapDefaultOrg] == "true",
		repo: provisioning.ResourceRepositoryInfo{
			Type:      config.Spec.Type,
			Title:     config.Spec.Title,
			Namespace: config.Namespace,
			Name:      config.Name,
		},
		reader:  repo,
		urls:    urls,
		clients: clients,
		config:  config,
	}, nil
}

type parser struct {
	// The target repository
	repo provisioning.ResourceRepositoryInfo

	// reader allows reading files from the repository (e.g. _folder.json for parent UID lookup)
	reader repository.Reader

	// for repositories that have URL support
	urls repository.RepositoryWithURLs

	config *provisioning.Repository

	// ResourceClients give access to k8s apis
	clients ResourceClients

	// fileProvisioned marks the bootstrap repository, which is registered in every org over
	// one mounted directory: there a file's own namespace picks the org that provisions it.
	fileProvisioned bool

	// defaultOrg marks the one bootstrap repository that owns the manifests naming no
	// namespace. Which org is the default comes from the setting, so the registrar stamps it
	// on the object rather than the parser inferring it from the namespace.
	defaultOrg bool
}

// namespaceOrDefaultOrg names the owner of a file for an error message, since a file that
// names no namespace still has one -- the default org's.
func namespaceOrDefaultOrg(ns string) string {
	if ns == "" {
		return "the default org"
	}
	return ns
}

// fileProvisioned reports whether Grafana registered this repository from a mounted
// directory rather than a user connecting it.
func fileProvisioned(config *provisioning.Repository) bool {
	meta, err := utils.MetaAccessor(config)
	if err != nil {
		return false
	}
	manager, ok := meta.GetManagerProperties()
	return ok && manager.Kind == utils.ManagerKindFileProvisioning
}

type ParsedResource struct {
	// Original file Info
	Info *repository.FileInfo

	// The repository details
	Repo provisioning.ResourceRepositoryInfo

	// Resource URLs
	URLs *provisioning.RepositoryURLs

	// Check for classic file types (dashboard.json, etc)
	Classic provisioning.ClassicFileType

	// Parsed contents
	Obj *unstructured.Unstructured
	// invalidAnnotations counts the annotations dropped from the source file because
	// their values are not strings, so previews and syncs can report them.
	invalidAnnotations int
	// Metadata accessor for the file object
	Meta utils.GrafanaMetaAccessor

	// The Kind is defined in the file
	GVK schema.GroupVersionKind
	// The Resource is found by mapping Kind to the right apiserver
	GVR schema.GroupVersionResource
	// Client that can talk to this resource
	Client dynamic.ResourceInterface

	// FolderScoped reports whether this resource's kind carries the folder annotation
	// (i.e. lives in folders). Org-scoped kinds such as playlists are not folder-scoped
	// and must never have a folder annotation stamped onto them.
	FolderScoped bool

	// The Existing object (same name)
	// ?? do we need/want the whole thing??
	Existing *unstructured.Unstructured

	// Create or Update
	Action provisioning.ResourceAction

	// SkipStrictValidation requests FieldValidation=Ignore on the apiserver
	// write. Used by in-place renames so that a path/folder change cannot be
	// blocked by strict schema validation of an unchanged spec — a dashboard
	// that already lives in the cluster (e.g. saved before stricter CUE
	// schemas were enforced) must remain renameable.
	SkipStrictValidation bool

	// ForceCreate skips Run()'s own existence check -- for a caller that
	// already checked once and would otherwise race that check.
	ForceCreate bool

	// The results from dry run
	DryRunResponse *unstructured.Unstructured

	// When the value has been saved in the grafana database
	Upsert *unstructured.Unstructured

	// If we got some Errors
	Errors []string

	// keepNamespace writes the namespace back into the file. Only a bootstrap repository
	// outside the default org needs it: the file is its only record of which org owns the
	// resource, and an edit that drops it hands the resource to the default org.
	keepNamespace bool
}

func (r *parser) Parse(ctx context.Context, info *repository.FileInfo) (parsed *ParsedResource, err error) {
	parsed = &ParsedResource{
		Info: info,
		Repo: r.repo,
	}

	if err := IsPathSupported(info.Path); err != nil {
		return nil, NewResourceValidationError(err)
	}

	var gvk *schema.GroupVersionKind
	parsed.Obj, gvk, parsed.Classic, err = ParseFileResource(ctx, info)
	if err != nil {
		return nil, err
	}

	parsed.GVK = *gvk

	if r.urls != nil {
		parsed.URLs, err = r.urls.ResourceURLs(ctx, info)
		if err != nil {
			return nil, fmt.Errorf("load resource URLs: %w", err)
		}
	}

	if parsed.GVK.Group == folder.GROUP && parsed.GVK.Kind == folder.FolderResourceInfo.GroupVersionKind().Kind {
		// _folder.json is a system-managed folder manifest written by the provisioning
		// layer. It is the only folder-typed file allowed through the files endpoint
		// (e.g. for GET requests).
		if !IsFolderMetadataFile(info.Path) {
			return nil, NewResourceValidationError(errors.New("cannot declare folders through files"))
		}
	}

	// Remove the internal dashboard UID, version and id if they exist. The
	// deprecated internal ID is likewise owned by the storage layer, not the
	// repository file, so strip its label too. Otherwise a repo-authored ID
	// would ride a create straight past the uniqueness guard, which relies on
	// an eventually-consistent search index and so lets duplicate IDs through
	// when several dashboards are created within a single sync operation. With
	// the label cleared, storage mints a fresh unique ID on create and restores
	// the previous value on update.
	if parsed.GVK.Group == dashboard.GROUP && parsed.GVK.Kind == "Dashboard" {
		unstructured.RemoveNestedField(parsed.Obj.Object, "spec", "uid")
		unstructured.RemoveNestedField(parsed.Obj.Object, "spec", "version")
		unstructured.RemoveNestedField(parsed.Obj.Object, "spec", "id") // now managed as a label
		unstructured.RemoveNestedField(parsed.Obj.Object, "metadata", "labels", utils.LabelKeyDeprecatedInternalID)
	}

	parsed.Meta, err = utils.MetaAccessor(parsed.Obj)
	if err != nil {
		return nil, fmt.Errorf("get meta accessor: %w", err)
	}
	obj := parsed.Obj

	// Validate the namespace
	switch ns := obj.GetNamespace(); {
	case ns == r.repo.Namespace:
	case ns == "" && (!r.fileProvisioned || r.defaultOrg):
		// A file that names no namespace is the default org's, and for every other
		// repository the repository's own namespace is the only one it can mean.
	case !r.fileProvisioned:
		return nil, NewResourceValidationError(errors.New("the file namespace does not match target namespace"))
	default:
		// Another org's bootstrap repository reads the same directory and provisions it.
		return nil, NewResourceValidationError(fmt.Errorf("%w: %s", ErrForeignNamespace, namespaceOrDefaultOrg(ns)))
	}
	parsed.keepNamespace = r.fileProvisioned && !r.defaultOrg
	obj.SetNamespace(r.repo.Namespace)

	annotations, dropped := annotationsForGrafana(info.Path, obj.Object)
	obj.SetAnnotations(annotations)
	parsed.invalidAnnotations = dropped
	parsed.Meta.SetManagerProperties(utils.ManagerProperties{
		Kind:     utils.ManagerKindRepo,
		Identity: r.repo.Name,
	})
	parsed.Meta.SetSourceProperties(utils.SourceProperties{
		Path:     info.Path, // joinPathWithRef(info.Path, info.Ref),
		Checksum: info.Hash,
	})

	if obj.GetName() == "" {
		if obj.GetGenerateName() == "" {
			return nil, NewResourceValidationError(ErrMissingName)
		}
		// Generate a new UID
		obj.SetName(obj.GetGenerateName() + util.GenerateShortUID())
	}

	if errs := validation.IsValidGrafanaName(obj.GetName()); len(errs) > 0 {
		return nil, NewResourceValidationError(field.Invalid(field.NewPath("metadata", "name"), obj.GetName(), strings.Join(errs, "; ")))
	}

	obj.SetUID("")             // clear identifiers
	obj.SetResourceVersion("") // clear identifiers

	// FIXME: remove this check once we have better unit tests
	if r.clients == nil {
		return parsed, fmt.Errorf("no clients configured")
	}

	// TODO: catch the not found gvk error to return bad request
	parsed.Client, parsed.GVR, err = r.clients.ForKind(ctx, parsed.GVK)
	if err != nil {
		return nil, NewResourceValidationError(fmt.Errorf("get client for kind: %w", err))
	}

	// Calculate the folder identifier from the file path, but only for resources that
	// are contained in folders. Org-scoped resources (those not folder-scoped in the
	// configured supported set) must not have a folder annotation stamped onto them:
	// it would be meaningless and possibly dangling.
	parsed.FolderScoped = supportsFolderAnnotation(r.clients.SupportedResources(), parsed.GVK)
	if info.Path != "" && parsed.FolderScoped {
		parsed.Meta.SetFolder(r.resolveFolderID(ctx, info))
	}

	return parsed, nil
}

// resolveFolderID derives the folder annotation value for a folder-contained
// resource from its file path. When the parent directory has a _folder.json,
// its stable UID is preferred over the hash-derived ID.
func (r *parser) resolveFolderID(ctx context.Context, info *repository.FileInfo) string {
	dirPath := safepath.Dir(info.Path)
	// _folder.json represents the directory it lives in, so its parent is one level above.
	if IsFolderMetadataFile(info.Path) {
		dirPath = safepath.Dir(dirPath)
	}
	if dirPath == "" {
		return RootFolder(r.config)
	}

	folderID := ParseFolder(dirPath, r.repo.Name).ID
	// When the parent folder has a _folder.json,
	// use the stable UID from that file instead of the hash-derived one.
	if r.reader != nil {
		if meta, _, err := ReadFolderMetadata(ctx, r.reader, dirPath, info.Ref); err == nil && meta.Name != "" {
			folderID = meta.Name
		} else if err != nil && errors.Is(err, repository.ErrRefNotFound) {
			// Target branch doesn't exist yet (e.g. new PR branch). Fall back to
			// the configured branch where _folder.json is already committed.
			if meta, _, err := ReadFolderMetadata(ctx, r.reader, dirPath, ""); err == nil && meta.Name != "" {
				folderID = meta.Name
			}
		}
	}
	return folderID
}

// SameIdentity reports whether f and other refer to the same Kubernetes
// resource: same metadata.name, API group, and kind.
func (f *ParsedResource) SameIdentity(other *ParsedResource) bool {
	if f == nil || other == nil {
		return false
	}
	return f.Obj.GetName() == other.Obj.GetName() &&
		f.GVK.Group == other.GVK.Group &&
		f.GVK.Kind == other.GVK.Kind
}

// ExistingFolder returns the grafana.app/folder annotation from the existing
// Grafana object, or "" when it has no real parent folder.
func (f *ParsedResource) ExistingFolder() string {
	if f.Existing == nil {
		return ""
	}
	meta, err := utils.MetaAccessor(f.Existing)
	if err != nil {
		return ""
	}
	return foldermodel.ToLegacyFolderUID(meta.GetFolder())
}

func (f *ParsedResource) IsFolder() bool {
	return f.GVR.GroupResource() == FolderResource.GroupResource()
}

// IsPreviewRead classifies a read using its ref; callers must use it only for reads.
// Folder manifests retain their existing authorization.
func (f *ParsedResource) IsPreviewRead(configuredBranch string) bool {
	return !f.IsFolder() && f.Info != nil && f.Info.Ref != "" && f.Info.Ref != configuredBranch
}

func (f *ParsedResource) DryRun(ctx context.Context) error {
	if f.DryRunResponse != nil {
		return nil // this already ran (and helpful for testing)
	}

	// FIXME: remove this check once we have better unit tests
	if f.Client == nil {
		return fmt.Errorf("no client configured")
	}

	// Use the same identity that would eventually write the resource (via Run)
	ctx, _, err := identity.WithProvisioningIdentity(ctx, f.Obj.GetNamespace())
	if err != nil {
		return err
	}

	fieldValidation := "Strict"
	if f.SkipStrictValidation || skipsStrictValidation(f.GVR) {
		fieldValidation = "Ignore"
	}

	// Handle deletion action separately
	if f.Action == provisioning.ResourceActionDelete {
		// For delete, we need the existing resource to validate deletion
		f.Existing, err = f.Client.Get(ctx, f.Obj.GetName(), metav1.GetOptions{})
		if err != nil {
			if apierrors.IsNotFound(err) {
				// Resource doesn't exist, nothing to delete - this is fine for dry run
				return nil
			}
			return fmt.Errorf("failed to get existing resource for delete dry run: %w", err)
		}

		// Check for ownership conflicts
		requestingManager := utils.ManagerProperties{
			Kind:     utils.ManagerKindRepo,
			Identity: f.Repo.Name,
		}
		if err := CheckResourceOwnership(ctx, f.Existing, f.Obj.GetName(), requestingManager); err != nil {
			return err
		}

		// For delete dry run, we simulate the delete operation
		// The dry run response will be the existing resource that would be deleted
		f.DryRunResponse = f.Existing.DeepCopy()
		return nil
	}

	// FIXME: shouldn't we check for the specific error?
	// Dry run CREATE or UPDATE
	f.Existing, _ = f.Client.Get(ctx, f.Obj.GetName(), metav1.GetOptions{})

	// Check for ownership conflicts after fetching existing resource
	requestingManager := utils.ManagerProperties{
		Kind:     utils.ManagerKindRepo,
		Identity: f.Repo.Name,
	}

	// Check for ownership conflicts after fetching existing resource
	if err := CheckResourceOwnership(ctx, f.Existing, f.Obj.GetName(), requestingManager); err != nil {
		return err
	}

	if f.Existing == nil {
		f.Action = provisioning.ResourceActionCreate
		f.DryRunResponse, err = f.Client.Create(ctx, f.Obj, metav1.CreateOptions{
			DryRun:          []string{"All"},
			FieldValidation: fieldValidation,
		})
	} else {
		f.Action = provisioning.ResourceActionUpdate
		// on updates, clear the deprecated internal id, it will be set to the previous value by the storage layer
		f.Meta.SetDeprecatedInternalID(0) // nolint:staticcheck
		// Carry the existing object's resourceVersion into the update. The parser
		// clears the RV on parse because it is not persisted in the repository file,
		// but some apiservers (e.g. playlists) reject an RV-less update. Dashboards
		// and folders tolerate it, so restoring the live RV is safe for all kinds.
		f.Obj.SetResourceVersion(f.Existing.GetResourceVersion())
		f.DryRunResponse, err = f.Client.Update(ctx, f.Obj, metav1.UpdateOptions{
			DryRun:          []string{"All"},
			FieldValidation: fieldValidation,
		})
	}
	return err
}

func (f *ParsedResource) Run(ctx context.Context) error {
	// FIXME: remove this check once we have better unit tests
	if f.Client == nil {
		return fmt.Errorf("unable to find client")
	}

	// Always use the provisioning identity when writing
	identityCtx, _, err := identity.WithProvisioningIdentity(ctx, f.Obj.GetNamespace())
	ctx, identitySpan := tracing.Start(identityCtx, "provisioning.resources.run_resource.set_identity")

	if err != nil {
		identitySpan.RecordError(err)
		identitySpan.End()
		return err
	}
	identitySpan.End()

	fieldValidation := "Strict"
	if f.SkipStrictValidation || skipsStrictValidation(f.GVR) {
		fieldValidation = "Ignore"
	}

	// Check for ownership conflicts
	requestingManager := utils.ManagerProperties{
		Kind:     utils.ManagerKindRepo,
		Identity: f.Repo.Name,
	}

	actionsCtx, actionsSpan := tracing.Start(ctx, "provisioning.resources.run_resource.actions")
	defer actionsSpan.End()

	// Handle deletion action
	if f.Action == provisioning.ResourceActionDelete {
		deleteCtx, deleteSpan := tracing.Start(actionsCtx, "provisioning.resources.run_resource.delete")
		deleteSpan.SetAttributes(attribute.String("resource.name", f.Obj.GetName()))

		// If we don't have existing resource from DryRun, fetch it now
		if f.DryRunResponse == nil {
			f.Existing, err = f.Client.Get(deleteCtx, f.Obj.GetName(), metav1.GetOptions{})
			if err != nil {
				deleteSpan.RecordError(err)
				if apierrors.IsNotFound(err) {
					// Resource doesn't exist, nothing to delete - this is fine
					deleteSpan.End()
					return nil
				}
				deleteSpan.End()
				return fmt.Errorf("failed to get existing resource for delete: %w", err)
			}
		}

		// Check ownership with the existing resource
		if err := CheckResourceOwnership(ctx, f.Existing, f.Obj.GetName(), requestingManager); err != nil {
			deleteSpan.RecordError(err)
			deleteSpan.End()
			return err
		}

		// Perform the actual delete
		err = f.Client.Delete(deleteCtx, f.Obj.GetName(), metav1.DeleteOptions{})
		if apierrors.IsNotFound(err) {
			err = nil // ignorable - resource was already deleted
		}
		if err != nil {
			deleteSpan.RecordError(err)
		}

		// Set the deleted resource as the result
		if err == nil && f.Existing != nil {
			f.Upsert = f.Existing.DeepCopy()
		}

		deleteSpan.End()
		return err
	}

	if done, err := f.forceCreate(actionsCtx); done {
		return err
	}

	// If we don't have existing resource from DryRun or a prior check, fetch it now
	if f.DryRunResponse == nil && f.Existing == nil {
		f.Existing, _ = f.Client.Get(actionsCtx, f.Obj.GetName(), metav1.GetOptions{})
	}

	// Check ownership with the existing resource (if any)
	if err := CheckResourceOwnership(ctx, f.Existing, f.Obj.GetName(), requestingManager); err != nil {
		return err
	}

	// If we have already tried loading existing, start with create
	if f.DryRunResponse != nil && f.Existing == nil {
		f.Action = provisioning.ResourceActionCreate
		createCtx, createSpan := tracing.Start(actionsCtx, "provisioning.resources.run_resource.create")
		createSpan.SetAttributes(attribute.String("resource.name", f.Obj.GetName()))
		f.Upsert, err = f.Client.Create(createCtx, f.Obj, metav1.CreateOptions{
			FieldValidation: fieldValidation,
		})
		if err != nil {
			createSpan.RecordError(err)
		}
		createSpan.End()

		if err == nil {
			return nil // it worked, return
		}
		// Only fall through to Update when the resource was already created.
		// For validation, permission, or any other non-conflict errors, return immediately.
		// Retrying with a different HTTP method won't help.
		if !apierrors.IsAlreadyExists(err) {
			return err
		}
	}

	// Try update, otherwise create
	f.Action = provisioning.ResourceActionUpdate

	// The update needs the live resourceVersion: the parser clears it on parse
	// (it is not stored in the repository file) and some apiservers (e.g.
	// playlists) reject an RV-less update. If we don't already have the existing
	// object (e.g. we fell through here after a create returned AlreadyExists),
	// fetch it now so we can carry its RV.
	if f.Existing == nil {
		existing, getErr := f.Client.Get(actionsCtx, f.Obj.GetName(), metav1.GetOptions{})
		switch {
		case getErr == nil:
			f.Existing = existing
		case apierrors.IsNotFound(getErr):
			// Expected when the resource doesn't exist yet; the update→create
			// fallback below handles it.
		default:
			return fmt.Errorf("get existing resource to carry resourceVersion into update: %w", getErr)
		}
	}

	// on updates, clear the deprecated internal id, it will be set to the previous value by the storage layer
	if f.Existing != nil {
		f.Meta.SetDeprecatedInternalID(0) // nolint:staticcheck
		f.Obj.SetResourceVersion(f.Existing.GetResourceVersion())
	}

	updateCtx, updateSpan := tracing.Start(actionsCtx, "provisioning.resources.run_resource.update")
	updateSpan.SetAttributes(attribute.String("resource.name", f.Obj.GetName()))
	f.Upsert, err = f.Client.Update(updateCtx, f.Obj, metav1.UpdateOptions{
		FieldValidation: fieldValidation,
	})
	if err != nil {
		updateSpan.RecordError(err)
	}
	updateSpan.End()

	if apierrors.IsNotFound(err) {
		f.Action = provisioning.ResourceActionCreate
		// The resource was deleted between the read and the update. Clear the
		// stale resourceVersion we carried for the update — create rejects it.
		f.Obj.SetResourceVersion("")
		fallbackCreateCtx, fallbackCreateSpan := tracing.Start(actionsCtx, "provisioning.resources.run_resource.create_fallback")
		fallbackCreateSpan.SetAttributes(attribute.String("resource.name", f.Obj.GetName()))
		f.Upsert, err = f.Client.Create(fallbackCreateCtx, f.Obj, metav1.CreateOptions{
			FieldValidation: fieldValidation,
		})
		if err != nil {
			fallbackCreateSpan.RecordError(err)
		}
		fallbackCreateSpan.End()
	}
	return err
}

// forceCreate creates the resource without Run()'s own existence check when
// ForceCreate is set. done is true when Run should return err as is (created, or
// failed for a reason other than the resource already existing).
func (f *ParsedResource) forceCreate(ctx context.Context) (done bool, err error) {
	if !f.ForceCreate {
		return false, nil
	}
	createFieldValidation := "Strict"
	if skipsStrictValidation(f.GVR) {
		createFieldValidation = "Ignore"
	}
	f.Action = provisioning.ResourceActionCreate
	createCtx, createSpan := tracing.Start(ctx, "provisioning.resources.run_resource.force_create")
	defer createSpan.End()
	createSpan.SetAttributes(attribute.String("resource.name", f.Obj.GetName()))
	f.Upsert, err = f.Client.Create(createCtx, f.Obj, metav1.CreateOptions{
		FieldValidation: createFieldValidation,
	})
	if err != nil {
		createSpan.RecordError(err)
	}
	if err == nil {
		return true, nil
	}
	// The existence check that set ForceCreate can be wrong (e.g. an
	// identity/RBAC mismatch reads as NotFound) -- fall through to the
	// same update path a normal create does on conflict, rather than
	// failing a resource that turns out to already exist.
	if !apierrors.IsAlreadyExists(err) {
		return true, err
	}
	return false, nil
}

// ToSaveBytes writes the resource name and its user annotations.
func (f *ParsedResource) ToSaveBytes() ([]byte, error) {
	obj := f.Obj.DeepCopy().Object
	delete(obj, "status")
	name := f.Obj.GetName()
	if name == "" {
		delete(obj, "metadata")
	} else {
		metadata := map[string]any{"name": name}
		if f.keepNamespace {
			metadata["namespace"] = f.Repo.Namespace
		}
		if annotations := annotationsForFile(f.Info.Path, obj); len(annotations) > 0 {
			metadata["annotations"] = annotations
		}
		obj["metadata"] = metadata
	}

	switch path.Ext(f.Info.Path) {
	// JSON pretty print
	case ".json":
		return json.MarshalIndent(obj, "", "  ")

	// Write the value as yaml
	case ".yaml", ".yml":
		return yaml.Marshal(obj)

	default:
		return nil, fmt.Errorf("unexpected format")
	}
}

func (f *ParsedResource) AsResourceWrapper() *provisioning.ResourceWrapper {
	info := f.Info
	res := provisioning.ResourceObjects{
		Type: provisioning.ResourceType{
			Classic: f.Classic,
		},
		Action: f.Action,
	}

	res.Type.Group = f.GVK.Group
	res.Type.Version = f.GVK.Version
	res.Type.Kind = f.GVK.Kind
	res.Type.Resource = f.GVR.Resource

	if f.Obj != nil {
		res.File = v0alpha1.Unstructured{Object: f.Obj.Object}
	}
	if f.Existing != nil {
		res.Existing = v0alpha1.Unstructured{Object: f.Existing.Object}
	}
	if f.Upsert != nil {
		res.Upsert = v0alpha1.Unstructured{Object: f.Upsert.Object}
	} else if f.DryRunResponse != nil {
		res.DryRun = v0alpha1.Unstructured{Object: f.DryRunResponse.Object}
	}
	wrap := &provisioning.ResourceWrapper{
		Path:       info.Path,
		Ref:        info.Ref,
		Hash:       info.Hash,
		Repository: f.Repo,
		URLs:       f.URLs,
		Timestamp:  info.Modified,
		Resource:   res,
		Errors:     f.Errors,
	}

	return wrap
}

func (f *ParsedResource) loadExisting(ctx context.Context) error {
	if f.Existing != nil || f.Client == nil || f.DryRunResponse != nil {
		return nil
	}

	ctx, _, err := identity.WithProvisioningIdentity(ctx, f.Obj.GetNamespace())
	if err != nil {
		return err
	}

	existing, err := f.Client.Get(ctx, f.Obj.GetName(), metav1.GetOptions{})
	if apierrors.IsNotFound(err) {
		return nil
	}
	if err != nil {
		return fmt.Errorf("get existing resource: %w", err)
	}
	f.Existing = existing
	return nil
}
