package export

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"reflect"
	"slices"
	"strings"

	apierrors "k8s.io/apimachinery/pkg/api/errors"
	"k8s.io/apimachinery/pkg/api/meta"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/apimachinery/pkg/runtime/schema"
	"k8s.io/apimachinery/pkg/util/sets"
	"k8s.io/client-go/dynamic"

	dashv0 "github.com/grafana/grafana/apps/dashboard/pkg/apis/dashboard/v0alpha1"
	dashv1 "github.com/grafana/grafana/apps/dashboard/pkg/apis/dashboard/v1"
	dashv1beta1 "github.com/grafana/grafana/apps/dashboard/pkg/apis/dashboard/v1beta1"
	provisioning "github.com/grafana/grafana/apps/provisioning/pkg/apis/provisioning/v0alpha1"
	"github.com/grafana/grafana/apps/provisioning/pkg/repository"
	"github.com/grafana/grafana/pkg/apimachinery/utils"
	"github.com/grafana/grafana/pkg/registry/apis/provisioning/jobs"
	"github.com/grafana/grafana/pkg/registry/apis/provisioning/resources"
	foldermodel "github.com/grafana/grafana/pkg/services/folder"
	"github.com/grafana/grafana/pkg/services/libraryelements"
	grafanautil "github.com/grafana/grafana/pkg/util"
)

// FIXME: This is used to make sure we save dashboards in the apiVersion they were original saved in
// When requesting v0 or v2 dashboards over the v1 api -- the backend tries (and fails!) to convert values
// The response status indicates the original stored version, so we can then request it in an un-converted form
type conversionShim = func(ctx context.Context, item *unstructured.Unstructured) (*unstructured.Unstructured, error)

var errAlphaLibraryPanelStatusOnly = errors.New("alpha returned panel settings only in status, without spec.additionalProperties; retry when v1beta1 is available to export without losing settings")

func clientForExport(ctx context.Context, clients resources.ResourceClients, kind schema.GroupKind) (dynamic.ResourceInterface, schema.GroupVersionResource, error) {
	client, gvr, err := clients.ForKind(ctx, kind.WithVersion(""))
	beta := dashv1beta1.LibraryPanelResourceInfo
	if err != nil || gvr.GroupResource() != beta.GroupResource() || gvr.Version == dashv1beta1.VERSION {
		return client, gvr, err
	}
	// Export has no input file declaring an apiVersion. Prefer the beta
	// representation when served, but do not require it during rollout.
	betaClient, betaGVR, err := clients.ForKind(ctx, beta.GroupVersionKind())
	// Discovery returns NotFound for an unserved version and NoKindMatch
	// when the version is served but does not include LibraryPanel.
	if meta.IsNoMatchError(err) || apierrors.IsNotFound(err) {
		return client, gvr, nil
	}
	return betaClient, betaGVR, err
}

func conversionForExport(gvr schema.GroupVersionResource, clients resources.ResourceClients) conversionShim {
	if gvr.GroupResource() == resources.DashboardResource.GroupResource() {
		return newDashboardConversionShim(gvr, clients)
	}
	if gvr == dashv0.LibraryPanelResourceInfo.GroupVersionResource() {
		return preserveAlphaLibraryPanelSettings
	}
	if gvr == dashv1beta1.LibraryPanelResourceInfo.GroupVersionResource() {
		return exportPortableLibraryPanel
	}
	return nil
}

// A Git file must import into an empty instance, not just update its source.
// Keep a historical value that fails strict beta validation in the served alpha
// format. The alpha-only rollout path must not assume the new mirror exists.
func exportPortableLibraryPanel(_ context.Context, item *unstructured.Unstructured) (*unstructured.Unstructured, error) {
	var beta dashv1beta1.LibraryPanel
	if err := runtime.DefaultUnstructuredConverter.FromUnstructured(item.Object, &beta); err != nil {
		return nil, err
	}
	if errs := libraryelements.ValidateLibraryPanelStorageFields(beta.Spec); len(errs) > 0 {
		return nil, errs.ToAggregate()
	}
	spec, err := json.Marshal(beta.Spec)
	if err != nil {
		return nil, err
	}
	if len(dashv1.ValidateLibraryPanelSpec(spec)) == 0 {
		return item, nil
	}
	alpha, err := libraryelements.LibraryPanelToV0Alpha1(&beta)
	if err != nil {
		return nil, err
	}
	roundTrip, err := libraryelements.LibraryPanelToV1Beta1(alpha)
	if err != nil {
		return nil, err
	}
	if !reflect.DeepEqual(beta.Spec, roundTrip.Spec) {
		return nil, fmt.Errorf("library panel %q cannot be exported as alpha without changing its settings", item.GetName())
	}
	obj, err := runtime.DefaultUnstructuredConverter.ToUnstructured(alpha)
	if err != nil {
		return nil, err
	}
	return &unstructured.Unstructured{Object: obj}, nil
}

func preserveAlphaLibraryPanelSettings(_ context.Context, item *unstructured.Unstructured) (*unstructured.Unstructured, error) {
	value, _, err := unstructured.NestedFieldNoCopy(item.Object, "status", "missing")
	if err != nil || value == nil {
		return item, err
	}
	missing, ok := value.(map[string]any)
	if !ok {
		return nil, fmt.Errorf("library panel %q status.missing must be an object", item.GetName())
	}
	mirrored, _, err := unstructured.NestedFieldNoCopy(item.Object, "spec", "additionalProperties")
	if err != nil {
		return nil, err
	}
	if mirrored == nil {
		if len(missing) == 0 {
			return item, nil
		}
		// Old alpha servers omit this field and reject it on strict import.
		// Absent evidence of support, don't synthesize it or let the writer drop the settings.
		return nil, errAlphaLibraryPanelStatusOnly
	}
	if _, ok := mirrored.(map[string]any); !ok {
		return nil, fmt.Errorf("library panel %q spec.additionalProperties must be an object", item.GetName())
	}
	// Only refresh the field when the alpha response already carries it.
	copy := item.DeepCopy()
	if err := unstructured.SetNestedMap(copy.Object, missing, "spec", "additionalProperties"); err != nil {
		return nil, err
	}
	return copy, nil
}

func ExportResources(ctx context.Context, options provisioning.ExportJobOptions, clients resources.ResourceClients, repositoryResources resources.RepositoryResources, progress jobs.JobProgressRecorder, generateNewUIDs bool) error {
	progress.SetMessage(ctx, "start resource export")
	for _, supported := range clients.SupportedResources() {
		// skip folders as we do them first... so only non-folder kinds here
		if supported.GroupKind == resources.FolderKind.GroupKind() {
			continue
		}

		client, gvr, err := clientForExport(ctx, clients, supported.GroupKind)
		if err != nil {
			return fmt.Errorf("get client for %s: %w", supported.Kind, err)
		}

		progress.SetMessage(ctx, fmt.Sprintf("export %s", gvr.Resource))

		if err := exportResource(ctx, options, client, conversionForExport(gvr, clients), repositoryResources, progress, generateNewUIDs); err != nil {
			return fmt.Errorf("export %s: %w", gvr.Resource, err)
		}
	}

	return nil
}

// ExportSpecificResources exports the explicit list of resources named in
// options.Resources. It shares the per-item write path with ExportResources
// (manager-identity skip, conversion shim, UID regeneration) but resolves
// items via Get rather than listing the namespace.
//
// Each reference is resolved against its own kind/group via discovery, so any
// kind the admission validator accepts can be selectively exported. The
// same conversion shims as a bulk export are applied. A reference whose kind
// cannot be resolved is recorded as a failed item in the job summary.
//
// Unlike the full export, this does not write the entire instance folder tree.
// Named folders and all their descendants are exported as long
// as they are not managed by another manager.
// Named folders are moved to the top of the repository.
func ExportSpecificResources(ctx context.Context, options provisioning.ExportJobOptions, folderClient dynamic.ResourceInterface, clients resources.ResourceClients, repositoryResources resources.RepositoryResources, progress jobs.JobProgressRecorder, generateNewUIDs bool) error {
	progress.SetMessage(ctx, "start selective resource export")

	// Cache the client and export conversion so each kind is discovered once.
	type resolvedKind struct {
		client dynamic.ResourceInterface
		gvr    schema.GroupVersionResource
		shim   conversionShim
	}
	resolved := make(map[schema.GroupKind]resolvedKind)

	// pendingResources holds the fetched, non-folder resources. They are written only
	// after their folder ancestry has been exported so each one resolves to its
	// correct nested path.
	var pendingResources []pendingResource

	// folderUIDs accumulates every folder to write: explicitly named folders plus
	// the parent folder of each requested resource. The ancestry of the parent
	// folders is written too
	var folderUIDs []string

	// namedFolderUIDs are the folders the caller named.
	namedFolderUIDs := sets.New[string]()

	for _, ref := range options.Resources {
		kind := schema.GroupKind{Group: ref.Group, Kind: ref.Kind}

		// Leave the action unset on the error paths below: the recorder treats
		// FileActionIgnored results as non-fatal, and we want the caller's
		// bad/unresolvable reference to escalate the job state.
		result := jobs.NewGroupKindResult(ref.Name, ref.Group, ref.Kind)

		rk, ok := resolved[kind]
		if !ok {
			client, gvr, err := clientForExport(ctx, clients, kind)
			if err != nil {
				result.WithError(fmt.Errorf("resolve client for kind %q: %w", kindLabel(ref.Kind), err))
				progress.Record(ctx, result.Build())
				if err := progress.TooManyErrors(); err != nil {
					return err
				}
				continue
			}

			rk = resolvedKind{client: client, gvr: gvr, shim: conversionForExport(gvr, clients)}
			resolved[kind] = rk
		}

		// An explicitly named folder is exported as part of the folder tree
		// (with its ancestry) rather than as a standalone resource file.
		if rk.gvr.GroupResource() == resources.FolderResource.GroupResource() {
			// The admission validator rejects this too. Without it, the walk below
			// would treat every top-level folder as a child of the root.
			if foldermodel.IsRootFolderUID(ref.Name) {
				result.WithError(errors.New("the root folder cannot be selected; select its subfolders instead"))
				progress.Record(ctx, result.Build())
				if err := progress.TooManyErrors(); err != nil {
					return err
				}
				continue
			}
			folderUIDs = append(folderUIDs, ref.Name)
			namedFolderUIDs.Insert(ref.Name)
			continue
		}

		item, err := rk.client.Get(ctx, ref.Name, metav1.GetOptions{})
		if err != nil {
			if apierrors.IsNotFound(err) {
				result.WithError(fmt.Errorf("%s %q not found", kindLabel(ref.Kind), ref.Name))
			} else {
				result.WithError(fmt.Errorf("get %s %q: %w", kindLabel(ref.Kind), ref.Name, err))
			}
			progress.Record(ctx, result.Build())
			if err := progress.TooManyErrors(); err != nil {
				return err
			}
			continue
		}

		// Record the parent folder so its ancestry is exported before the
		// resource is written. Meta extraction failures are surfaced by
		// exportItem when the resource is written below.
		if meta, err := utils.MetaAccessor(item); err == nil {
			if folder := meta.GetFolder(); folder != "" {
				folderUIDs = append(folderUIDs, folder)
			}
		}
		pendingResources = append(pendingResources, pendingResource{item: item, shim: rk.shim})
	}

	// A named folder stands for its whole subtree: every subfolder is written
	// to the repository and its resources are exported too.
	// detachedFolderUIDs holds the named folders that are written without their ancestors.
	detachedFolderUIDs := sets.New[string]()
	// contentFolderUIDs are the folders whose resources are exported: the named
	// folders that can be exported, and all their subfolders.
	var contentFolderUIDs sets.Set[string]
	var subfolders []resources.Folder
	if namedFolderUIDs.Len() > 0 {
		listing, err := listSubfolders(ctx, folderClient, namedFolderUIDs)
		if err != nil {
			return err
		}
		folderGVK := schema.GroupVersionKind{Group: resources.FolderKind.Group, Kind: resources.FolderKind.Kind}
		for _, uid := range sets.List(listing.managedNamedFolderUIDs) {
			namedFolderUIDs.Delete(uid)
			result := jobs.NewGVKResult(uid, folderGVK).
				WithError(fmt.Errorf("folder %q is managed by another manager or generated by another app and cannot be exported", uid)).
				Build()
			progress.Record(ctx, result)
			if err := progress.TooManyErrors(); err != nil {
				return err
			}
		}
		// The caller did not name these subfolders, so they only get a warning.
		for _, uid := range slices.Sorted(maps.Keys(listing.managedSubfolderOwnerByUID)) {
			result := jobs.NewGVKResult(uid, folderGVK).
				WithAction(repository.FileActionIgnored).
				WithWarning(fmt.Errorf("subfolder skipped, with everything below it: %w", resources.NewFolderManagedByOtherError(uid, listing.managedSubfolderOwnerByUID[uid]))).
				Build()
			progress.Record(ctx, result)
		}
		detachedFolderUIDs = listing.detachedFolderUIDs
		contentFolderUIDs = namedFolderUIDs.Clone()
		for _, f := range listing.descendants {
			contentFolderUIDs.Insert(f.ID)
		}
		subfolders = listing.descendants
	}

	if err := exportFolderAncestry(ctx, options, folderClient, repositoryResources, progress, folderUIDs, subfolders, detachedFolderUIDs); err != nil {
		return err
	}

	// exportedKeys lets the folder expansion below skip a resource that was also named
	// on its own, so it is written once.
	exportedKeys := sets.New[string]()
	for _, p := range pendingResources {
		exportedKeys.Insert(resourceKey(p.item))
		if err := exportItem(ctx, p.item, options, p.shim, repositoryResources, progress, generateNewUIDs, true); err != nil {
			return err
		}
	}

	return exportFolderContents(ctx, options, clients, repositoryResources, progress, generateNewUIDs, contentFolderUIDs, exportedKeys)
}

type pendingResource struct {
	item *unstructured.Unstructured
	shim conversionShim
}

func resourceKey(item *unstructured.Unstructured) string {
	return item.GroupVersionKind().GroupKind().String() + "/" + item.GetName()
}

// exportFolderContents exports the resources in the folders. The caller did not
// name these resources, so managed ones are skipped without an error.
//
// FIXME: we list every resource of each folder-scoped kind and filter by folder
// in memory. The list call has no folder filter for these kinds.
func exportFolderContents(
	ctx context.Context,
	options provisioning.ExportJobOptions,
	clients resources.ResourceClients,
	repositoryResources resources.RepositoryResources,
	progress jobs.JobProgressRecorder,
	generateNewUIDs bool,
	folderUIDs sets.Set[string],
	skipKeys sets.Set[string],
) error {
	if folderUIDs.Len() == 0 {
		return nil
	}

	progress.SetMessage(ctx, "export resources in selected folders")
	for _, supported := range clients.SupportedResources() {
		if !supported.IsFolderScoped() || supported.GroupKind == resources.FolderKind.GroupKind() {
			continue
		}

		client, gvr, err := clients.ForKind(ctx, schema.GroupVersionKind{Group: supported.Group, Kind: supported.Kind})
		if err != nil {
			return fmt.Errorf("get client for %s: %w", supported.Kind, err)
		}

		var shim conversionShim
		if gvr.GroupResource() == resources.DashboardResource.GroupResource() {
			shim = newDashboardConversionShim(gvr, clients)
		}

		err = resources.ForEach(ctx, client, func(item *unstructured.Unstructured) error {
			meta, err := utils.MetaAccessor(item)
			if err != nil {
				return fmt.Errorf("extracting meta accessor for resource %s: %w", item.GetName(), err)
			}
			if !folderUIDs.Has(meta.GetFolder()) {
				return nil
			}
			if skipKeys.Has(resourceKey(item)) {
				return nil
			}
			return exportItem(ctx, item, options, shim, repositoryResources, progress, generateNewUIDs, false)
		})
		if err != nil {
			return fmt.Errorf("export %s in selected folders: %w", gvr.Resource, err)
		}
	}

	return nil
}

// kindLabel returns a human-readable label for a resource kind, falling back to
// a generic noun when the kind is unset so user-facing messages still read
// correctly.
func kindLabel(kind string) string {
	if kind == "" {
		return "resource"
	}
	return kind
}

// sloAppResourcePrefix identifies dashboards and folders generated by the
// Grafana SLO app. These are derived artifacts (the SLO definition is the
// source of truth) whose names contain underscores that are invalid resource
// names on sync-back, so they must never be exported to a repository. This is a
// stopgap keyed on the name until the SLO app stamps a manager kind that the
// standard managed-resource skip can filter on instead.
const sloAppResourcePrefix = "grafana_slo_app-"

// isAppGeneratedResource reports whether name belongs to a resource generated by
// another Grafana app that must be excluded from export.
// Only the SLO app is recognised today.
func isAppGeneratedResource(name string) bool {
	return strings.HasPrefix(name, sloAppResourcePrefix)
}

func exportResource(ctx context.Context,
	options provisioning.ExportJobOptions,
	client dynamic.ResourceInterface,
	shim conversionShim,
	repositoryResources resources.RepositoryResources,
	progress jobs.JobProgressRecorder,
	generateNewUIDs bool,
) error {
	// FIXME: using k8s list will force evrything into one version -- we really want the original saved version
	// this will work well enough for now, but needs to be revisted as we have a bigger mix of active versions
	return resources.ForEach(ctx, client, func(item *unstructured.Unstructured) error {
		return exportItem(ctx, item, options, shim, repositoryResources, progress, generateNewUIDs, false)
	})
}

// exportItem writes a single resource to the repository, applying the shared
// ignore/shim/UID-regen rules. When explicitlyRequested is true, a managed
// resource produces an error: the caller named a resource that cannot be
// exported, so the job should surface that failure rather than silently
// dropping it. The bulk path keeps the quiet ignore since encountering
// managed resources is expected when iterating the whole namespace.
func exportItem(ctx context.Context,
	item *unstructured.Unstructured,
	options provisioning.ExportJobOptions,
	shim conversionShim,
	repositoryResources resources.RepositoryResources,
	progress jobs.JobProgressRecorder,
	generateNewUIDs bool,
	explicitlyRequested bool,
) error {
	gvk := item.GroupVersionKind()
	name := item.GetName()
	resultBuilder := jobs.NewGVKResult(name, gvk).WithAction(repository.FileActionCreated)

	// Derive a human name from the item's kind so user-facing messages read
	// correctly for any exported resource, not just dashboards.
	kindName := kindLabel(gvk.Kind)

	// App-generated resources (e.g. SLO-app dashboards) are derived artifacts
	// with underscore names that are invalid on sync-back; skip them like
	// managed resources. Mirror the managed-resource behaviour: quietly ignore
	// on the bulk path, but fail an explicit request so a caller that named an
	// unexportable resource sees it in the job summary.
	if isAppGeneratedResource(name) {
		if explicitlyRequested {
			resultBuilder.WithError(fmt.Errorf("%s %q is generated by another app and cannot be exported", kindName, name))
			progress.Record(ctx, resultBuilder.Build())
			return progress.TooManyErrors()
		}
		resultBuilder.WithAction(repository.FileActionIgnored)
		progress.Record(ctx, resultBuilder.Build())
		return nil
	}

	meta, err := utils.MetaAccessor(item)
	if err != nil {
		metaError := fmt.Errorf("extracting meta accessor for resource %s: %w", name, err)
		// Keep the default (created) action so the failure is counted rather
		// than silently discarded as an ignored result.
		resultBuilder.WithError(metaError)
		progress.Record(ctx, resultBuilder.Build())
		return progress.TooManyErrors()
	}

	manager, managed := meta.GetManagerProperties()
	if managed {
		if explicitlyRequested {
			// Leave the default action in place: the recorder discards errors
			// on FileActionIgnored results, and we want this failure to count.
			resultBuilder.WithError(fmt.Errorf("%s %q is managed by %q and cannot be exported", kindName, name, manager.Kind))
			progress.Record(ctx, resultBuilder.Build())
			return progress.TooManyErrors()
		}
		resultBuilder.WithAction(repository.FileActionIgnored)
		progress.Record(ctx, resultBuilder.Build())
		return nil
	}

	if shim != nil {
		item, err = shim(ctx, item)
	}
	if errors.Is(err, errAlphaLibraryPanelStatusOnly) {
		progress.Record(ctx, resultBuilder.AsSkipped().WithWarning(err).Build())
		return nil
	}

	if err == nil && generateNewUIDs {
		item = item.DeepCopy()
		item.SetName(grafanautil.GenerateShortUID())
	}

	if err == nil {
		var path string
		var size int
		path, size, err = repositoryResources.WriteResourceFileFromObject(ctx, item, resources.WriteOptions{
			Path: options.Path,
			Ref:  options.Branch,
		})
		resultBuilder.WithPath(path).WithBytes(size)
	}

	if errors.Is(err, resources.ErrAlreadyInRepository) {
		resultBuilder.WithAction(repository.FileActionIgnored)
	} else if err != nil {
		// Keep the default (created) action so the error is counted: recording a
		// genuine write failure as FileActionIgnored would let the recorder
		// discard the error and pass the export off as successful.
		resultBuilder.WithError(fmt.Errorf("writing resource file for %s: %w", name, err))
	}

	progress.Record(ctx, resultBuilder.Build())
	return progress.TooManyErrors()
}

// newDashboardConversionShim returns a conversionShim that keeps each exported
// dashboard's body and apiVersion consistent. The export lists dashboards at the
// preferred version, which lossily converts any dashboard stored at a different
// version, so we re-Get the un-converted object through a dynamic client pinned
// to the stored version. v0 is the exception: a file labeled v0alpha1 cannot be
// loaded by the frontend dashboard loader (nor the provisioning preview path)
// once it is synced back, so v0 dashboards are fetched (losslessly) as v1.
func newDashboardConversionShim(gvr schema.GroupVersionResource, clients resources.ResourceClients) conversionShim {
	versionClients := make(map[string]dynamic.ResourceInterface)
	return func(ctx context.Context, item *unstructured.Unstructured) (*unstructured.Unstructured, error) {
		// Check if there's a stored version in the conversion status.
		// This indicates the original API version the dashboard was created with.
		storedVersion, _, _ := unstructured.NestedString(item.Object, "status", "conversion", "storedVersion")
		if storedVersion != "" {
			// Fetch the un-converted object at its stored version. v0 is exported as
			// v1 instead: a v0alpha1-labeled file cannot be loaded once synced back,
			// and v0 maps to v1 losslessly.
			fetchVersion := storedVersion
			if strings.HasPrefix(storedVersion, "v0") {
				fetchVersion = resources.DashboardResource.Version
			}

			versionClient, ok := versionClients[fetchVersion]
			if !ok {
				versionGVR := schema.GroupVersionResource{
					Group:    gvr.Group,
					Version:  fetchVersion,
					Resource: gvr.Resource,
				}
				var err error
				versionClient, _, err = clients.ForResource(ctx, versionGVR)
				if err != nil {
					return nil, fmt.Errorf("get client for version %s: %w", fetchVersion, err)
				}
				versionClients[fetchVersion] = versionClient
			}
			return versionClient.Get(ctx, item.GetName(), metav1.GetOptions{})
		}

		// If conversion failed but there's no storedVersion, this is an error condition
		failed, _, _ := unstructured.NestedBool(item.Object, "status", "conversion", "failed")
		if failed {
			return nil, fmt.Errorf("conversion failed but no storedVersion available")
		}

		return item, nil
	}
}
