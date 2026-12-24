package sync

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"sync"
	"time"

	"go.opentelemetry.io/otel/attribute"
	"go.opentelemetry.io/otel/trace"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime/schema"

	"github.com/grafana/grafana-app-sdk/logging"
	dashboard "github.com/grafana/grafana/apps/dashboard/pkg/apis/dashboard/v0alpha1"
	"github.com/grafana/grafana/apps/provisioning/pkg/quotas"
	"github.com/grafana/grafana/apps/provisioning/pkg/repository"
	"github.com/grafana/grafana/apps/provisioning/pkg/safepath"
	"github.com/grafana/grafana/pkg/cmd/grafana-cli/logger"
	"github.com/grafana/grafana/pkg/infra/tracing"
	"github.com/grafana/grafana/pkg/registry/apis/provisioning/jobs"
	"github.com/grafana/grafana/pkg/registry/apis/provisioning/resources"
)

// FullSync computes and applies the diff between a repository state and Grafana, honoring ordering, quotas,
// and folder metadata. It orchestrates compare, quota check, and phased application of deletions and creations.
func FullSync(
	ctx context.Context,
	repo repository.Reader,
	compare CompareFn,
	clients resources.ResourceClients,
	currentRef string,
	repositoryResources resources.RepositoryResources,
	progress jobs.JobProgressRecorder,
	tracer tracing.Tracer,
	maxSyncWorkers int,
	metrics jobs.JobMetrics,
	quotaTracker quotas.QuotaTracker,
	resourceTimeout time.Duration,
) error {
	syncStart := time.Now()
	cfg := repo.Config()

	ctx, span := tracer.Start(ctx, "provisioning.sync.full")
	defer span.End()
	defer func() {
		metrics.RecordSyncDuration(jobs.SyncTypeFull, time.Since(syncStart))
	}()

	ensureFolderCtx, ensureFolderSpan := tracer.Start(ctx, "provisioning.sync.full.ensure_folder_exists")
	// Ensure the configured folder exists and is managed by the repository
	rootFolder := resources.RootFolder(cfg)
	if rootFolder != "" {
		if err := repositoryResources.EnsureFolderExists(ensureFolderCtx, resources.Folder{
			ID:    rootFolder, // will not change if exists
			Title: cfg.Spec.Title,
			Path:  "", // at the root of the repository
		}, ""); err != nil {
			ensureFolderSpan.RecordError(err)
			ensureFolderSpan.End()

			// An unmanaged collision on the root folder is the user-facing
			// outcome of "Delete and keep resources" + reconnect with the
			// same name. Surface it as a per-resource validation warning in
			// the pull job output and stop cleanly: no children can be
			// placed under an unclaimed root, but failing the whole job
			// hides the actual cause.
			if _, ok := errors.AsType[*resources.ResourceUnmanagedConflictError](err); ok {
				progress.Record(ctx, jobs.NewFolderResult("").
					WithName(rootFolder).
					WithAction(repository.FileActionCreated).
					WithError(err).
					Build())
				progress.SetFinalMessage(ctx, "root folder cannot be claimed by this repository")
				return nil
			}
			return tracing.Error(span, fmt.Errorf("create root folder: %w", err))
		}
	}
	ensureFolderSpan.End()

	compareCtx, compareSpan := tracer.Start(ctx, "provisioning.sync.full.compare")
	var changes []ResourceFileChange
	var missingFolderMetadata []string
	var invalidFolderMetadata []*resources.InvalidFolderMetadata
	err := instrumentedFullSyncPhase(jobs.FullSyncPhaseCompare, func() (err error) {
		changes, missingFolderMetadata, invalidFolderMetadata, err = compare(compareCtx, repo, repositoryResources, currentRef)
		return
	}, metrics)
	compareSpan.End()

	if err != nil {
		return tracing.Error(span, fmt.Errorf("compare changes: %w", err))
	}

	if len(missingFolderMetadata) > 0 {
		logging.FromContext(ctx).Info("missing folder metadata detected", "count", len(missingFolderMetadata))
		changeActions := make(map[string]repository.FileAction, len(changes))
		for _, c := range changes {
			changeActions[c.Path] = c.Action
		}
		for _, p := range missingFolderMetadata {
			builder := jobs.NewFolderResult(p).
				WithWarning(resources.NewMissingFolderMetadata(p))
			if action, ok := changeActions[p]; ok {
				builder = builder.WithAction(action)
			} else {
				builder = builder.WithAction(repository.FileActionIgnored)
			}
			progress.Record(ctx, builder.Build())
		}
	}

	if len(invalidFolderMetadata) > 0 {
		logging.FromContext(ctx).Info("invalid folder metadata detected", "count", len(invalidFolderMetadata))
		for _, invalid := range invalidFolderMetadata {
			action := invalid.Action
			if action == "" {
				action = repository.FileActionIgnored
			}
			progress.Record(ctx, jobs.NewFolderResult(invalid.Path).
				WithAction(action).
				WithWarning(invalid).
				Build())
		}
	}

	if len(changes) == 0 {
		progress.SetFinalMessage(ctx, "no changes to sync")
		return nil
	}

	// Detect file renames: collapse delete+create pairs that share the same
	// content hash into a single update so K8s UIDs are preserved.
	_, renameSpan := tracer.Start(ctx, "provisioning.sync.full.detect_renames")
	changes = DetectRenames(changes)
	renameSpan.End()

	// Check quota before applying changes
	if err := checkQuotaBeforeSync(ctx, repo, changes, tracer); err != nil {
		span.SetAttributes(attribute.Bool("pre_check_quota", false))
		progress.Record(ctx, jobs.NewResourceResult().WithError(err).Build())
		progress.SetFinalMessage(ctx, "sync skipped: repository is already over quota and incoming changes do not free enough resources")

		return nil
	}
	span.SetAttributes(attribute.Bool("pre_check_quota", true))

	return applyChanges(ctx, changes, clients, currentRef, repositoryResources, progress, tracer, maxSyncWorkers, metrics, quotaTracker, resourceTimeout)
}

// shouldSkipChange checks if a change should be skipped based on previous failures on parent/child folders.
// If there is a previous failure on the path, we don't need to process the change as it will fail anyway.
func shouldSkipChange(ctx context.Context, change ResourceFileChange, progress jobs.JobProgressRecorder, tracer tracing.Tracer) bool {
	if change.Action != repository.FileActionDeleted && progress.HasDirPathFailedCreation(change.Path) {
		skipCtx, skipSpan := tracer.Start(ctx, "provisioning.sync.full.apply_changes.skip_nested_resource")
		skipSpan.SetAttributes(attribute.String("path", change.Path))

		progress.Record(skipCtx, jobs.NewPathOnlyResult(change.Path).
			WithError(fmt.Errorf("resource was not processed because the parent folder could not be created")).
			AsSkipped().
			Build())
		skipSpan.End()
		return true
	}

	if change.Action == repository.FileActionDeleted && safepath.IsDir(change.Path) && progress.HasDirPathFailedDeletion(change.Path) {
		skipCtx, skipSpan := tracer.Start(ctx, "provisioning.sync.full.apply_changes.skip_folder_with_failed_deletions")
		skipSpan.SetAttributes(attribute.String("path", change.Path))
		progress.Record(skipCtx, jobs.NewResourceResult().
			WithGroup(resources.FolderKind.Group).
			WithKind(resources.FolderKind.Kind).
			WithPath(change.Path).
			WithError(fmt.Errorf("folder was not processed because children resources in its path could not be deleted")).
			AsSkipped().
			Build())
		skipSpan.End()
		return true
	}

	return false
}

// applyChange applies a single resource or folder change, handling delete/create/update and recording progress.
// A create deferred by quota returns true without recording a result, so it can be retried after other writes finish.
// folderMoves lists the stable-UID folder relocations in this batch so the
// folder-path ensure can tolerate the same UID temporarily existing at both its
// old and new path — but only for the current folder and its relocating ancestors
// (see relocatingFoldersForPath). It is empty for non-folder changes.
func applyChange(
	ctx context.Context,
	change ResourceFileChange,
	clients resources.ResourceClients,
	currentRef string,
	repositoryResources resources.RepositoryResources,
	progress jobs.JobProgressRecorder,
	tracer tracing.Tracer,
	quotaTracker quotas.QuotaTracker,
	folderMoves []folderMove,
	writtenPanels *sync.Map,
	stopOnFolderQuota bool,
) bool {
	if ctx.Err() != nil {
		return false
	}

	if shouldSkipChange(ctx, change, progress, tracer) {
		return false
	}

	// A file that cannot be synced: nothing to write, only the warning to report.
	if change.Action == repository.FileActionIgnored && change.Warning != nil {
		progress.Record(ctx, jobs.NewPathOnlyResult(change.Path).
			WithAction(change.Action).
			WithWarning(change.Warning).
			Build())
		return false
	}

	if change.Action == repository.FileActionDeleted {
		deleteCtx, deleteSpan := tracer.Start(ctx, "provisioning.sync.full.apply_changes.delete")
		resultBuilder := jobs.NewPathOnlyResult(change.Path).WithAction(change.Action)

		if change.Existing == nil || change.Existing.Name == "" {
			result := resultBuilder.WithError(fmt.Errorf("processing deletion for file %s: missing existing reference", change.Path)).Build()
			progress.Record(deleteCtx, result)
			deleteSpan.RecordError(result.Error())
			deleteSpan.End()
			return false
		}

		versionlessGVR := schema.GroupVersionResource{
			Group:    change.Existing.Group,
			Resource: change.Existing.Resource,
		}

		if writtenPanels != nil && versionlessGVR.GroupResource() == dashboard.LibraryPanelResourceInfo.GroupResource() {
			if written, _ := writtenPanels.Load(change.Existing.Name); written == true {
				// Only the old path disappeared. The live panel still consumes quota.
				progress.Record(deleteCtx, resultBuilder.WithName(change.Existing.Name).WithGVK(dashboard.LibraryPanelResourceInfo.GroupVersionKind()).Build())
				deleteSpan.End()
				return false
			}
		}

		// TODO: should we use the clients or the resource manager instead?
		client, gvk, err := clients.ForResource(deleteCtx, versionlessGVR)
		if err != nil {
			resultBuilder.WithError(fmt.Errorf("get client for deleted object: %w", err)).
				WithName(change.Existing.Name).
				WithGroup(change.Existing.Group).
				WithKind(versionlessGVR.Resource) // could not find a kind
			progress.Record(deleteCtx, resultBuilder.Build())
			deleteSpan.End()
			return false
		}

		resultBuilder.WithName(change.Existing.Name).
			WithGVK(gvk)

		if err := client.Delete(deleteCtx, change.Existing.Name, metav1.DeleteOptions{}); err != nil {
			resultBuilder.WithError(fmt.Errorf("deleting resource %s/%s %s: %w", change.Existing.Group, gvk.Kind, change.Existing.Name, err))
		} else {
			quotaTracker.Release()
			if writtenPanels != nil && versionlessGVR.GroupResource() == dashboard.LibraryPanelResourceInfo.GroupResource() {
				writtenPanels.Delete(change.Existing.Name)
			}
			if change.Warning != nil {
				resultBuilder.WithWarning(change.Warning)
			}
			// Clear the deleted folder's stale in-memory entry so the same
			// full sync can recreate that folder at a new path when _folder.json
			// preserves the UID.
			if safepath.IsDir(change.Path) {
				logging.FromContext(deleteCtx).Debug("folder tree entry removed after delete", "path", change.Path, "uid", change.Existing.Name)
				repositoryResources.RemoveFolderFromTree(change.Existing.Name)
			}
		}
		progress.Record(deleteCtx, resultBuilder.Build())
		deleteSpan.End()
		return false
	}

	// Handle folders based on action type
	// Quota for folder creation is enforced by the beforeCreate hook inside EnsureFolderPathExist.
	if safepath.IsDir(change.Path) {
		ensureFolderCtx, ensureFolderSpan := tracer.Start(ctx, "provisioning.sync.full.apply_changes.ensure_folder_exists")
		resultBuilder := jobs.NewFolderResult(change.Path).WithAction(change.Action)

		var ensureOpts []resources.EnsurePathOption
		if change.Existing != nil && (change.Action == repository.FileActionUpdated || change.FolderRenamed) {
			// This folder is itself relocating: force the full ancestor walk so its
			// stale tree entry is not skipped by the early-return optimisation.
			ensureOpts = append(ensureOpts, resources.WithForceWalk())
		}
		// Exempt only the moving folders on this path's own ancestor chain from the
		// duplicate-UID guard, and bind each exemption to that folder's own
		// destination path. A commit that renames a parent and a child at once
		// resolves the parent's still-old-path UID during the child's ancestor walk,
		// so the child's ensure must tolerate the parent's UID at the parent's new
		// path. Binding to the destination path stops a descendant that reuses a
		// relocating ancestor's UID from hijacking that folder's object at the
		// descendant's own (different) path.
		for _, m := range relocatingFoldersForPath(change.Path, folderMoves) {
			ensureOpts = append(ensureOpts, resources.WithRelocatingUIDs(m.Path, m.UID))
		}

		folder, err := repositoryResources.EnsureFolderPathExist(ensureFolderCtx, change.Path, currentRef, ensureOpts...)
		if err != nil {
			var quotaErr *quotas.QuotaExceededError
			if stopOnFolderQuota && errors.As(err, &quotaErr) {
				ensureFolderSpan.End()
				return true
			}
			resultBuilder.WithError(fmt.Errorf("ensuring folder exists at path %s: %w", change.Path, err))
			ensureFolderSpan.RecordError(err)
			ensureFolderSpan.End()
			progress.Record(ctx, resultBuilder.Build())

			return false
		}

		resultBuilder.WithName(folder)
		progress.Record(ensureFolderCtx, resultBuilder.Build())
		ensureFolderSpan.End()
		return false
	}

	if change.Action == repository.FileActionCreated && !quotaTracker.TryAcquire() {
		return true
	}

	// Create the result builder before the write so its duration reflects the
	// write itself; name and GVK are filled in from the result below.
	resultBuilder := jobs.NewResourceResult().WithAction(change.Action).WithPath(change.Path)

	writeCtx, writeSpan := tracer.Start(ctx, "provisioning.sync.full.apply_changes.write_resource_from_file")
	var name string
	var gvk schema.GroupVersionKind
	var size int
	var err error

	// Pass the existing resource's content hash so the write can skip strict
	// schema validation when the content is unchanged (e.g. a re-parenting
	// caused by a folder UID change, or a pure path rename detected by
	// DetectRenames). This prevents legacy resources from being rejected by
	// validation rules introduced after they were first persisted.
	var writeOpts []resources.WriteResourceOption
	if change.Existing != nil && change.Existing.Hash != "" {
		writeOpts = append(writeOpts, resources.WithExistingHash(change.Existing.Hash))
	}

	if change.Action == repository.FileActionUpdated && change.Existing != nil && change.Existing.Name != "" {
		oldGVR := schema.GroupVersionResource{
			Group:    change.Existing.Group,
			Resource: change.Existing.Resource,
		}
		name, gvk, size, err = repositoryResources.ReplaceResourceFromFile(writeCtx, change.Path, currentRef, change.Existing.Name, oldGVR, writeOpts...)
	} else {
		name, gvk, size, err = repositoryResources.WriteResourceFromFile(writeCtx, change.Path, currentRef, writeOpts...)
	}
	// A replacement can persist the new UID and then fail deleting the previous one.
	// Protect the reported target on ambiguous replacement failures until the next sync.
	if writtenPanels != nil && name != "" && gvk.GroupKind() == dashboard.LibraryPanelResourceInfo.GroupVersionKind().GroupKind() &&
		(err == nil || errors.Is(err, resources.ErrInvalidAnnotations) || errors.Is(err, resources.ErrResourceManagedByOtherFile) ||
			(change.Action == repository.FileActionUpdated && change.Existing != nil && change.Existing.Name != "" && change.Existing.Name != name)) {
		if markExistingPanel(writtenPanels, name) && change.Action == repository.FileActionCreated && (err == nil || !createdNothing(err)) {
			// Each create reserved a slot, even when several files reused the same UID.
			quotaTracker.Release()
		}
	}
	resultBuilder.WithName(name).WithGVK(gvk).WithBytes(size)
	if err != nil {
		if change.Action == repository.FileActionCreated && createdNothing(err) {
			quotaTracker.Release()
		}
		writeSpan.RecordError(err)
		resultBuilder.WithError(fmt.Errorf("writing resource from file %s: %w", change.Path, err))
	}

	progress.Record(writeCtx, resultBuilder.Build())
	writeSpan.End()
	return false
}

// markExistingPanel reports reuse only for UIDs seeded by deferred deletions.
// Cleanup and writes run in separate phases, so membership is stable during writes.
func markExistingPanel(panels *sync.Map, name string) bool {
	if _, tracked := panels.Load(name); !tracked {
		return false
	}
	panels.Store(name, true)
	return true
}

// instrumentedFullSyncPhase records timing metrics around a full-sync phase.
func instrumentedFullSyncPhase(phase jobs.FullSyncPhase, fn func() error, metrics jobs.JobMetrics) error {
	phaseStart := time.Now()
	err := fn()
	metrics.RecordFullSyncPhase(phase, time.Since(phaseStart))
	return err
}

// applyChanges orders and executes the diff so folders are only removed after
// their contents have been deleted or re-parented.
func applyChanges(
	ctx context.Context,
	changes []ResourceFileChange,
	clients resources.ResourceClients,
	currentRef string,
	repositoryResources resources.RepositoryResources,
	progress jobs.JobProgressRecorder,
	tracer tracing.Tracer,
	maxSyncWorkers int,
	metrics jobs.JobMetrics,
	quotaTracker quotas.QuotaTracker,
	resourceTimeout time.Duration,
) error {
	progress.SetTotal(ctx, len(changes))

	_, applyChangesSpan := tracer.Start(ctx, "provisioning.sync.full.apply_changes",
		trace.WithAttributes(attribute.Int("changes_count", len(changes))),
	)
	defer applyChangesSpan.End()

	buckets := categorizeChanges(changes)
	// A move with edits can appear as a create plus a deferred delete.
	// Track the identities returned by successful writes across both write phases.
	var writtenPanels *sync.Map
	if len(buckets.panelDeletions) > 0 {
		writtenPanels = &sync.Map{}
		// false marks an existing UID awaiting deletion, true a surviving write.
		for _, deletion := range buckets.panelDeletions {
			if deletion.Existing != nil {
				writtenPanels.Store(deletion.Existing.Name, false)
			}
		}
	}

	// Collect the stable-UID folder relocations in this batch. Each folder ensure
	// then exempts only the moving folders on its own ancestor chain from the
	// duplicate-UID guard, so a commit that renames a parent and a child at once
	// no longer fails when the child's ancestor walk resolves the parent's
	// still-old-path UID.
	folderMoves := collectFolderMoves(buckets.folderCreations)

	// Folder renames (FolderRenamed) are net-zero: each creates a new folder
	// and deletes the old one in the cleanup phase. Temporarily raise the
	// quota limit so the creations succeed before the deletions free the slots.
	// Deferred panel deletes may fail or be skipped. Only spend slots they actually free.
	if buckets.folderRenames > 0 {
		quotaTracker.AllowOverLimit(buckets.folderRenames)
	}

	applyChangesSpan.SetAttributes(
		attribute.Int("file_renames", len(buckets.fileRenames)),
		attribute.Int("file_deletions", len(buckets.fileDeletions)+len(buckets.panelDeletions)),
		attribute.Int("folder_deletions", len(buckets.folderDeletions)+len(buckets.panelFolderDeletions)),
		attribute.Int("orphan_folder_cleanups", len(buckets.orphanFolderCleanups)),
		attribute.Int("folder_creations", len(buckets.folderCreations)),
		attribute.Int("file_creations", len(buckets.fileCreations)),
	)

	if len(buckets.fileDeletions) > 0 {
		if err := instrumentedFullSyncPhase(jobs.FullSyncPhaseFileDeletions, func() error {
			return applyResourcesInParallel(ctx, buckets.fileDeletions, clients, currentRef, repositoryResources, progress, tracer, maxSyncWorkers, quotaTracker, resourceTimeout, writtenPanels)
		}, metrics); err != nil {
			return err
		}
	}

	cleanupPanels := func() error {
		if len(buckets.panelDeletions) > 0 {
			if err := instrumentedFullSyncPhase(jobs.FullSyncPhaseFileDeletions, func() error {
				return applyResourcesInParallel(ctx, buckets.panelDeletions, clients, currentRef, repositoryResources, progress, tracer, maxSyncWorkers, quotaTracker, resourceTimeout, writtenPanels)
			}, metrics); err != nil {
				return err
			}
		}

		if len(buckets.panelFolderDeletions) > 0 {
			if err := instrumentedFullSyncPhase(jobs.FullSyncPhaseFolderDeletions, func() error {
				// Folder deletions do not ensure a folder path, so no relocations are needed.
				return applyFoldersSerially(ctx, buckets.panelFolderDeletions, clients, currentRef, repositoryResources, progress, tracer, quotaTracker, resourceTimeout, nil, false)
			}, metrics); err != nil {
				return err
			}
		}

		buckets.panelDeletions = nil
		buckets.panelFolderDeletions = nil
		return nil
	}

	// Only retry after checking every outstanding file at this revision. A moved
	// panel keeps its UID, but its new parent may need a temporary slot.
	moveTargets := make(map[string]string)
	resolveQuota := func(files []ResourceFileChange, denied error) error {
		inspector, ok := repositoryResources.(interface {
			InspectResourceFile(context.Context, string, string) (*resources.ParsedResource, error)
		})
		if !ok || currentRef == "" {
			return denied
		}
		protected := make(map[string]bool)
		for i, change := range files {
			if change.Action == repository.FileActionIgnored {
				continue
			}
			var parsed *resources.ParsedResource
			var err error
			wrapWithTimeout(ctx, resourceTimeout, func(readCtx context.Context) {
				parsed, err = inspector.InspectResourceFile(readCtx, change.Path, currentRef)
			})
			if err != nil {
				return fmt.Errorf("inspecting %s before panel cleanup: %w", change.Path, err)
			}
			if parsed == nil || parsed.Obj == nil {
				return denied
			}
			if parsed.GVK.GroupKind() == dashboard.LibraryPanelResourceInfo.GroupVersionKind().GroupKind() {
				if pending, ok := writtenPanels.Load(parsed.Obj.GetName()); ok && pending == false {
					protected[parsed.Obj.GetName()] = true
					if change.Action == repository.FileActionCreated {
						// Keep the original UID even if the move fails.
						writtenPanels.Store(parsed.Obj.GetName(), true)
						files[i].Action = repository.FileActionRenamed
						moveTargets[parsed.Obj.GetName()] = change.Path
					}
				}
			}
			collectPanelReferences(parsed.Obj.Object["spec"], writtenPanels, protected)
		}
		ancestors := pendingMoveAncestors(files)
		if len(protected) == 0 && len(ancestors) == 0 {
			return cleanupPanels()
		}
		// Keep ancestors until pending moves and protected panels have been processed.
		var deferredPanels, deferredFolders []ResourceFileChange
		ready := buckets.panelDeletions[:0]
		for _, deletion := range buckets.panelDeletions {
			if deletion.Existing == nil || protected[deletion.Existing.Name] {
				deferredPanels = append(deferredPanels, deletion)
				for dir := safepath.Dir(deletion.Path); dir != ""; dir = safepath.Dir(dir) {
					ancestors[dir] = true
				}
			} else {
				ready = append(ready, deletion)
			}
		}
		readyFolders := buckets.panelFolderDeletions[:0]
		for _, folder := range buckets.panelFolderDeletions {
			if ancestors[folder.Path] {
				deferredFolders = append(deferredFolders, folder)
			} else {
				readyFolders = append(readyFolders, folder)
			}
		}
		buckets.panelDeletions, buckets.panelFolderDeletions = ready, readyFolders
		if err := cleanupPanels(); err != nil {
			return err
		}
		buckets.panelDeletions, buckets.panelFolderDeletions = deferredPanels, deferredFolders
		return nil
	}

	if len(buckets.folderCreations) > 0 {
		// Process folder creations/updates shallowest-first so that parent folders are set up (and their old tree entries removed)
		// before children are walked to ensure consistency in moves and renames.
		safepath.SortByDepth(buckets.folderCreations, func(c ResourceFileChange) string { return c.Path }, true)
		if err := instrumentedFullSyncPhase(jobs.FullSyncPhaseFolderCreations, func() error {
			err := applyFoldersSerially(ctx, buckets.folderCreations, clients, currentRef, repositoryResources, progress, tracer, quotaTracker, resourceTimeout, folderMoves, writtenPanels != nil)
			blocked, ok := err.(*quotaBlockedChanges)
			if !ok {
				return err
			}
			// In-place updates can drop live dashboard references. Apply them
			// before spending the quota freed by removing those panels.
			updates, remaining := splitInPlaceUpdates(buckets.fileCreations, blocked.pending)
			if len(updates) > 0 {
				if err := applyResourcesInParallel(ctx, updates, clients, currentRef, repositoryResources, progress, tracer, maxSyncWorkers, quotaTracker, resourceTimeout, writtenPanels); err != nil {
					return err
				}
				buckets.fileCreations = remaining
			}
			files := slices.Concat(buckets.fileRenames, buckets.fileCreations)
			if err := resolveQuota(files, blocked); err != nil {
				return err
			}
			buckets.fileRenames = files[:len(buckets.fileRenames)]
			buckets.fileCreations = files[len(buckets.fileRenames):]
			// Only a destination replacing a deferred source folder can
			// borrow its slot. Do not lend it to unrelated creates.
			replacements := panelFolderReplacements(moveTargets, buckets.panelDeletions, buckets.panelFolderDeletions, blocked.pending)
			allowance := 0
			for _, folder := range blocked.pending {
				overlap := 0
				if replacements[folder.Path] {
					allowance++
					overlap = allowance
				}
				err := quotas.WithTemporaryAllowance(quotaTracker, overlap, func() error {
					return applyFoldersSerially(ctx, []ResourceFileChange{folder}, clients, currentRef, repositoryResources, progress, tracer, quotaTracker, resourceTimeout, folderMoves, writtenPanels != nil)
				})
				if err != nil {
					return err
				}
			}
			return nil
		}, metrics); err != nil {
			return err
		}
	}

	if len(buckets.fileRenames) > 0 {
		if err := instrumentedFullSyncPhase(jobs.FullSyncPhaseFileRenames, func() error {
			return applyResourcesInParallel(ctx, buckets.fileRenames, clients, currentRef, repositoryResources, progress, tracer, maxSyncWorkers, quotaTracker, resourceTimeout, writtenPanels)
		}, metrics); err != nil {
			return err
		}
	}

	if len(buckets.folderDeletions) > 0 {
		if err := instrumentedFullSyncPhase(jobs.FullSyncPhaseFolderDeletions, func() error {
			// Folder deletions do not ensure a folder path, so no relocations are needed.
			return applyFoldersSerially(ctx, buckets.folderDeletions, clients, currentRef, repositoryResources, progress, tracer, quotaTracker, resourceTimeout, nil, false)
		}, metrics); err != nil {
			return err
		}
	}

	if len(buckets.fileCreations) > 0 {
		if err := instrumentedFullSyncPhase(jobs.FullSyncPhaseFileCreations, func() error {
			err := applyResourcesInParallel(ctx, buckets.fileCreations, clients, currentRef, repositoryResources, progress, tracer, maxSyncWorkers, quotaTracker, resourceTimeout, writtenPanels)
			blocked, ok := err.(*quotaBlockedChanges)
			if !ok {
				return err
			}
			files := blocked.pending
			if err := resolveQuota(files, blocked); err != nil {
				return err
			}

			return applyResourcesInParallel(ctx, blocked.pending, clients, currentRef, repositoryResources, progress, tracer, maxSyncWorkers, quotaTracker, resourceTimeout, writtenPanels)
		}, metrics); err != nil {
			return err
		}
	}

	if err := cleanupPanels(); err != nil {
		return err
	}

	orphanFolders := make([]ResourceFileChange, 0, buckets.folderRenames+len(buckets.orphanFolderCleanups))
	for _, c := range buckets.folderCreations {
		if c.FolderRenamed {
			orphanFolders = append(orphanFolders, c)
		}
	}
	orphanFolders = append(orphanFolders, buckets.orphanFolderCleanups...)
	return cleanupOrphanFolders(ctx, orphanFolders, repositoryResources, progress, tracer, metrics)
}

// folderMove is a stable-UID folder relocation: the folder keeps its UID but its
// path changes. Path is the destination (new) path; UID is the folder's UID.
type folderMove struct {
	Path string
	UID  string
}

// collectFolderMoves returns the stable-UID folder relocations in the batch: a
// folder whose UID is unchanged but whose path differs from where it currently
// lives. augmentChangesForFolderMoves rewrites a delete-old + create-new pair
// that share a _folder.json UID into a single FileActionUpdated whose
// Existing.Path is the old path and Path is the new path. These UIDs legitimately
// resolve to both the old and the new path during reconcile until the deferred
// cleanup deletes the old folder, so the duplicate-UID guard must tolerate them.
//
// Only proven path moves are collected. A FileActionUpdated whose Existing.Path
// equals Path is a same-path metadata update (title/hash change or child
// reparenting), not a relocation: it still needs WithForceWalk but must NOT
// contribute a relocating UID, otherwise a genuine duplicate-UID conflict on that
// path would be silently bypassed.
//
// FolderRenamed changes are excluded: there the folder's UID itself changed
// (a _folder.json UID edit or a revert to a hash-based ID), so the OLD UID is not
// relocating to a new path — exempting it would suppress a genuine conflict on
// that UID elsewhere in the same batch.
func collectFolderMoves(folderChanges []ResourceFileChange) []folderMove {
	var moves []folderMove
	for _, change := range folderChanges {
		if change.FolderRenamed || change.Action != repository.FileActionUpdated {
			continue
		}
		if change.Existing == nil || change.Existing.Name == "" {
			continue
		}

		oldPath := safepath.EnsureTrailingSlash(change.Existing.Path)
		newPath := safepath.EnsureTrailingSlash(change.Path)
		if oldPath == "" || newPath == "" || oldPath == newPath {
			continue
		}

		moves = append(moves, folderMove{Path: newPath, UID: change.Existing.Name})
	}
	return moves
}

// relocatingFoldersForPath returns the batch's folder moves whose destination
// path is an ancestor of (or equal to) the given path. Ensuring a folder walks
// its ancestors, so only the current folder and its relocating ancestors
// legitimately need the duplicate-UID guard bypassed. Each returned move keeps
// its own destination path so the caller can bind the exemption to that exact
// path, keeping a descendant that reuses a relocating ancestor's UID from
// hijacking that folder's object.
func relocatingFoldersForPath(path string, moves []folderMove) []folderMove {
	path = safepath.EnsureTrailingSlash(path)
	var matches []folderMove
	for _, m := range moves {
		// InDir is a prefix check; for directory paths (trailing slash) this
		// matches movePath == path and any descendant of movePath.
		movePath := safepath.EnsureTrailingSlash(m.Path)
		if movePath != "" && safepath.InDir(path, movePath) {
			matches = append(matches, m)
		}
	}
	return matches
}

// changeBuckets groups resource changes by the phase in which they must be applied.
type changeBuckets struct {
	panelDeletions       []ResourceFileChange
	panelFolderDeletions []ResourceFileChange
	fileDeletions        []ResourceFileChange
	folderCreations      []ResourceFileChange
	fileRenames          []ResourceFileChange
	folderDeletions      []ResourceFileChange
	fileCreations        []ResourceFileChange
	orphanFolderCleanups []ResourceFileChange
	folderRenames        int
}

// categorizeChanges separates changes into ordered phases:
// 1. Non-panel file deletions (free up folder contents early, must happen before folder deletions)
// 2. Folder creations (destination folders must exist before renames/creates)
// 3. File renames (after destination folders exist, before old folders are deleted)
// 4. Folder deletions for folders that are already empty
// 5. File creations/updates (must happen after folder creations)
// 6. Library panel deletions (dashboard writes may remove the last references)
// 7. Folder deletions for ancestors of deleted panels
// 8. Deferred folder deletions (must happen after all children have been re-parented)
// It also counts folder renames so callers can temporarily lift the quota for the
// creation phase (the matching deletions happen later in the old-folder cleanup).
func categorizeChanges(changes []ResourceFileChange) changeBuckets {
	var buckets changeBuckets
	panel := dashboard.LibraryPanelResourceInfo.GroupResource()
	panelFolders := make(map[string]bool)
	for _, change := range changes {
		isFolder := safepath.IsDir(change.Path)

		switch {
		case change.Action == repository.FileActionRenamed && !isFolder:
			buckets.fileRenames = append(buckets.fileRenames, change)
		case change.Action == repository.FileActionDeleted && !isFolder:
			if existing := change.Existing; existing != nil && existing.Group == panel.Group && existing.Resource == panel.Resource {
				buckets.panelDeletions = append(buckets.panelDeletions, change)
				for dir := safepath.Dir(change.Path); dir != ""; dir = safepath.Dir(dir) {
					panelFolders[dir] = true
				}
				continue
			}
			buckets.fileDeletions = append(buckets.fileDeletions, change)
		case change.IsOrphanFolderCleanup():
			buckets.orphanFolderCleanups = append(buckets.orphanFolderCleanups, change)
		case change.Action == repository.FileActionDeleted && isFolder:
			buckets.folderDeletions = append(buckets.folderDeletions, change)
		case isFolder:
			buckets.folderCreations = append(buckets.folderCreations, change)
			if change.FolderRenamed {
				buckets.folderRenames++
			}
		default:
			buckets.fileCreations = append(buckets.fileCreations, change)
		}
	}
	// Preserve the deepest-first order supplied by compare in both phases.
	if len(panelFolders) > 0 {
		early := buckets.folderDeletions[:0]
		for _, folder := range buckets.folderDeletions {
			if panelFolders[folder.Path] {
				buckets.panelFolderDeletions = append(buckets.panelFolderDeletions, folder)
			} else {
				early = append(early, folder)
			}
		}
		buckets.folderDeletions = early
	}
	return buckets
}

// cleanupOrphanFolders deletes folders that must survive until all child
// resources have been deleted or re-parented.
func cleanupOrphanFolders(
	ctx context.Context,
	orphanFolders []ResourceFileChange,
	repositoryResources resources.RepositoryResources,
	progress jobs.JobProgressRecorder,
	tracer tracing.Tracer,
	metrics jobs.JobMetrics,
) error {
	type orphanFolder struct {
		Path         string
		UID          string
		Reason       string
		ErrorContext string
	}

	var orphanFoldersToDelete []orphanFolder
	for _, change := range orphanFolders {
		if change.FolderRenamed && change.Existing != nil {
			orphanFoldersToDelete = append(orphanFoldersToDelete, orphanFolder{
				Path:         change.Path,
				UID:          change.Existing.Name,
				Reason:       change.Reason,
				ErrorContext: "old folder " + change.Existing.Name + " after UID change",
			})
		}
		if change.IsOrphanFolderCleanup() {
			orphanFoldersToDelete = append(orphanFoldersToDelete, orphanFolder{
				Path:         change.Path,
				UID:          change.Existing.Name,
				Reason:       change.Reason,
				ErrorContext: "orphan folder " + change.Existing.Name,
			})
		}
	}

	if len(orphanFolders) == 0 {
		return nil
	}

	logging.FromContext(ctx).Info("deferred folder cleanup", "count", len(orphanFolders))
	return instrumentedFullSyncPhase(jobs.FullSyncPhaseOldFolderCleanup, func() error {
		safepath.SortByDepth(orphanFoldersToDelete, func(f orphanFolder) string { return f.Path }, false)
		for _, folder := range orphanFoldersToDelete {
			if ctx.Err() != nil {
				break
			}

			if err := progress.TooManyErrors(); err != nil {
				return err
			}

			if progress.HasDirPathFailedCreation(folder.Path) ||
				progress.HasDirPathFailedDeletion(folder.Path) ||
				progress.HasChildPathFailedCreation(folder.Path) ||
				progress.HasChildPathFailedUpdate(folder.Path) {
				skipCtx, skipSpan := tracer.Start(ctx, "provisioning.sync.full.apply_changes.skip_orphan_folder_deletion")
				progress.Record(skipCtx, jobs.NewFolderResult(folder.Path).
					WithName(folder.UID).
					WithReason(folder.Reason).
					WithError(fmt.Errorf("folder was not deleted because dependent path changes failed")).
					AsSkipped().
					Build())
				skipSpan.End()
				continue
			}

			resultBuilder := jobs.NewFolderResult(folder.Path).
				WithAction(repository.FileActionDeleted).
				WithName(folder.UID).
				WithReason(folder.Reason)
			if err := repositoryResources.RemoveFolder(ctx, folder.UID); err != nil {
				resultBuilder.WithError(fmt.Errorf("delete %s: %w", folder.ErrorContext, err))
			}
			progress.Record(ctx, resultBuilder.Build())
		}
		return nil
	}, metrics)
}

// applyFoldersSerially processes folder changes one by one. folderMoves lists the
// stable-UID folder relocations in this batch, forwarded to each folder ensure
// (empty for deletion phases).
func applyFoldersSerially(
	ctx context.Context,
	folders []ResourceFileChange,
	clients resources.ResourceClients,
	currentRef string,
	repositoryResources resources.RepositoryResources,
	progress jobs.JobProgressRecorder,
	tracer tracing.Tracer,
	quotaTracker quotas.QuotaTracker,
	resourceTimeout time.Duration,
	folderMoves []folderMove,
	stopOnQuota bool,
) error {
	for index, folder := range folders {
		if ctx.Err() != nil {
			return ctx.Err()
		}

		if err := progress.TooManyErrors(); err != nil {
			return err
		}

		var blocked bool
		wrapWithTimeout(ctx, resourceTimeout, func(timeoutCtx context.Context) {
			blocked = applyChange(timeoutCtx, folder, clients, currentRef, repositoryResources, progress, tracer, quotaTracker, folderMoves, nil, stopOnQuota)
		})
		if blocked {
			// Neither dependent writes nor panel cleanup are safe without the parent.
			return &quotaBlockedChanges{quotas.NewQuotaExceededError(fmt.Errorf("cannot ensure %s before panel cleanup", folder.Path)), folders[index:]}
		}
	}

	return nil
}

// applyResourcesInParallel applies non-folder changes concurrently up to maxSyncWorkers.
// Folder changes are handled serially, this is for files.
func applyResourcesInParallel(
	ctx context.Context,
	resources []ResourceFileChange,
	clients resources.ResourceClients,
	currentRef string,
	repositoryResources resources.RepositoryResources,
	progress jobs.JobProgressRecorder,
	tracer tracing.Tracer,
	maxSyncWorkers int,
	quotaTracker quotas.QuotaTracker,
	resourceTimeout time.Duration,
	writtenPanels *sync.Map,
) error {
	if len(resources) == 0 {
		return nil
	}

	sem := make(chan struct{}, maxSyncWorkers)
	var wg sync.WaitGroup
	quotaBlocked := make([]bool, len(resources))

loop:
	for i, change := range resources {
		if progress.TooManyErrors() != nil || ctx.Err() != nil {
			break
		}
		select {
		case sem <- struct{}{}:
		case <-ctx.Done():
			break loop
		}
		wg.Go(func() {
			defer func() { <-sem }()
			// A previous worker may have failed while this task waited for a slot.
			if progress.TooManyErrors() == nil && ctx.Err() == nil {
				wrapWithTimeout(ctx, resourceTimeout, func(timeoutCtx context.Context) {
					quotaBlocked[i] = applyChange(timeoutCtx, change, clients, currentRef, repositoryResources, progress, tracer, quotaTracker, nil, writtenPanels, false)
				})
			}
		})
	}
	wg.Wait()

	// These files were blocked by quota before any write was attempted. Recheck
	// quota after active writes finish; if capacity is available, attempt the first
	// write. Keep this pass ordered so a manager-kind rejection can free capacity
	// for the next file. Stop before pending panel deletions or record a quota warning.
	for i, blocked := range quotaBlocked {
		if !blocked {
			continue
		}
		if progress.TooManyErrors() != nil || ctx.Err() != nil {
			break
		}
		change := resources[i]
		wrapWithTimeout(ctx, resourceTimeout, func(timeoutCtx context.Context) {
			blocked = applyChange(timeoutCtx, change, clients, currentRef, repositoryResources, progress, tracer, quotaTracker, nil, writtenPanels, false)
		})
		if blocked {
			// An unread file could adopt a panel UID or reference a panel.
			// Never delete panels to fund a write whose dependencies are unknown.
			if writtenPanels != nil {
				var pending []ResourceFileChange
				for j := i; j < len(resources); j++ {
					if quotaBlocked[j] {
						pending = append(pending, resources[j])
					}
				}
				return &quotaBlockedChanges{quotas.NewQuotaExceededError(fmt.Errorf("cannot write %s before panel cleanup", change.Path)), pending}
			}
			progress.Record(ctx, jobs.NewPathOnlyResult(change.Path).
				WithError(quotas.NewQuotaExceededError(fmt.Errorf("resource quota exceeded, skipping creation of %s", change.Path))).
				AsSkipped().
				Build())
		}
	}

	if err := progress.TooManyErrors(); err != nil {
		return err
	}
	return ctx.Err()
}

// defaultResourceTimeout is the fallback per-resource apply timeout used when a
// non-positive timeout is passed to wrapWithTimeout. Callers normally supply the
// configured value (see the [provisioning] sync_resource_timeout setting); this
// only guards against a caller passing <=0. Kept in sync with the setting's
// default by convention, not by reference (this package does not import setting).
const defaultResourceTimeout = 30 * time.Second

// wrapWithTimeout runs fn with a context derived from ctx that is cancelled after
// the given duration, or earlier if ctx itself is cancelled or already has a
// nearer deadline. A non-positive timeout falls back to defaultResourceTimeout so
// a resource apply is always bounded.
func wrapWithTimeout(ctx context.Context, timeout time.Duration, fn func(context.Context)) {
	if timeout <= 0 {
		timeout = defaultResourceTimeout
	}

	timeoutCtx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()

	fn(timeoutCtx)
}

// checkQuotaBeforeSync checks if the repository is over quota and if the sync would exceed the quota limit.
// Returns a QuotaExceededError if the sync should be blocked, nil otherwise.
func checkQuotaBeforeSync(ctx context.Context, repo repository.Repository, changes []ResourceFileChange, tracer tracing.Tracer) error {
	if !quotas.IsQuotaExceeded(repo.Config().Status.Conditions) {
		return nil
	}

	cfg := repo.Config()
	quotaUsage := quotas.NewQuotaUsageFromStats(cfg.Status.Stats)

	// Calculate the net change in resource count (positive for additions, negative for deletions)
	var netChange int64
	allDeletions := true
	for _, change := range changes {
		if change.Action != repository.FileActionDeleted {
			allDeletions = false
		}

		switch change.Action {
		case repository.FileActionCreated:
			netChange++
		case repository.FileActionDeleted:
			netChange--
		case repository.FileActionUpdated, repository.FileActionRenamed, repository.FileActionIgnored:
			// change does not affect quota
		default:
			logger.Error("unknown change action", "action", change.Action)
		}
	}

	// If only deletions, allow the sync since it can only reduce resource usage.
	if allDeletions {
		return nil
	}

	if !quotas.WouldStayWithinQuota(cfg.Status.Quota, quotaUsage, netChange) {
		return quotas.NewQuotaExceededError(fmt.Errorf(
			"usage %d/%d, incoming changes do not free enough resources",
			quotaUsage.TotalResources, cfg.Status.Quota.MaxResourcesPerRepository,
		))
	}

	return nil
}

type quotaBlockedChanges struct {
	error
	pending []ResourceFileChange
}

func (q *quotaBlockedChanges) Unwrap() error { return q.error }

func splitInPlaceUpdates(files, folders []ResourceFileChange) (updates, remaining []ResourceFileChange) {
	blocked := make(map[string]bool, len(folders))
	for _, folder := range folders {
		blocked[folder.Path] = true
	}
	for _, file := range files {
		waiting := false
		for dir := safepath.Dir(file.Path); dir != ""; dir = safepath.Dir(dir) {
			if blocked[dir] {
				waiting = true
				break
			}
		}
		if !waiting && file.Action == repository.FileActionUpdated && file.Existing != nil && (file.Existing.Path == "" || file.Existing.Path == file.Path) {
			updates = append(updates, file)
		} else {
			remaining = append(remaining, file)
		}
	}
	return
}

// Match each destination to at most one source ancestor awaiting deletion.
// Several panels leaving one folder must not grant several extra slots.
func panelFolderReplacements(targets map[string]string, panels, sources, pending []ResourceFileChange) map[string]bool {
	available := make(map[string]bool)
	for _, folder := range sources {
		available[folder.Path] = true
	}
	destinations := make(map[string]bool)
	for _, folder := range pending {
		if folder.Action == repository.FileActionCreated && !folder.FolderRenamed {
			destinations[folder.Path] = true
		}
	}
	candidates := make(map[string][]string)
	for _, panel := range panels {
		if panel.Existing == nil {
			continue
		}
		for dest := safepath.Dir(targets[panel.Existing.Name]); dest != ""; dest = safepath.Dir(dest) {
			if !destinations[dest] {
				continue
			}
			for source := safepath.Dir(panel.Path); source != ""; source = safepath.Dir(source) {
				if available[source] {
					candidates[dest] = append(candidates[dest], source)
				}
			}
		}
	}

	// Earlier retries consume ordinary slots freed by quota recovery first.
	// Reserve shared sources for later retries, reassigning a source only
	// when its destination can borrow from another ancestor.
	owner := make(map[string]string)
	var assign func(string, map[string]bool) bool
	assign = func(dest string, seen map[string]bool) bool {
		for _, source := range candidates[dest] {
			if seen[source] {
				continue
			}
			seen[source] = true
			if previous := owner[source]; previous == "" || assign(previous, seen) {
				owner[source] = dest
				return true
			}
		}
		return false
	}
	matched := make(map[string]bool)
	for i := len(pending) - 1; i >= 0; i-- {
		dest := pending[i].Path
		if !matched[dest] && assign(dest, make(map[string]bool)) {
			matched[dest] = true
		}
	}
	return matched
}

// A pending move still occupies its old folder during quota recovery.
func pendingMoveAncestors(files []ResourceFileChange) map[string]bool {
	ancestors := make(map[string]bool)
	for _, file := range files {
		if file.Action != repository.FileActionRenamed && file.Action != repository.FileActionUpdated {
			continue
		}
		if file.Existing == nil || file.Existing.Path == "" || file.Existing.Path == file.Path {
			continue
		}
		for dir := safepath.Dir(file.Existing.Path); dir != ""; dir = safepath.Dir(dir) {
			ancestors[dir] = true
		}
	}
	return ancestors
}

// Collect every tracked UID, including nested panels and escaped values.
func collectPanelReferences(value any, panels *sync.Map, protected map[string]bool) {
	switch v := value.(type) {
	case string:
		if _, ok := panels.Load(v); ok {
			protected[v] = true
		}
	case map[string]any:
		for _, item := range v {
			collectPanelReferences(item, panels, protected)
		}
	case []any:
		for _, item := range v {
			collectPanelReferences(item, panels, protected)
		}
	}
}
