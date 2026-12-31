import { defineFeatureEvents } from '@grafana/runtime/unstable';

import { canEditNotebooks } from '../permissions';
import { type NotebookScene } from '../scene/NotebookScene';
import { type NotebookBlockType } from '../scene/layout-notebook/edit/NotebookBlockTypeMenu';
import { type PanelElement } from '../types';
import { isNotebookEditUrl } from '../urls';

import { readAddedPanelShape, readNotebookShape } from './shape';
import {
  NOTEBOOK_ADDED_CELL_TYPE,
  NOTEBOOK_ADD_TARGET,
  type NotebookAddFailedProperties,
  type NotebookAddFailedReason,
  type NotebookAddTarget,
  type NotebookAutosaveConflictResolution,
  type NotebookAutosaveConflictResolvedProperties,
  type NotebookAutosaveFailedProperties,
  type NotebookAutosaveFailedReason,
  type NotebookAutosaveRetriedProperties,
  type NotebookBlockInsertedProperties,
  type NotebookBlockInsertVia,
  type NotebookCellAddedFromAddToNotebookProperties,
  type NotebookCommentsLoadedProperties,
  type NotebookCommentNewThreadStartedProperties,
  type NotebookCommentThreadCreatedProperties,
  type NotebookCommentReplyPostedProperties,
  type NotebookCommentEditedProperties,
  type NotebookCommentDeletedProperties,
  type NotebookCommentThreadResolutionChangedProperties,
  type NotebookCommentPanelOpenedProperties,
  type NotebookCommentPanelFilteredProperties,
  type NotebookCommentThreadSelectedProperties,
  type NotebookCommentLinkCopiedProperties,
  type NotebookCommentLinkOpenedProperties,
  type NotebookCommentActionFailedProperties,
  type NotebookCommentSurface,
  type NotebookCommentAction,
  type NotebookCommentPanelFilter,
  type NotebookCommentLinkOutcome,
  type NotebookCreatedProperties,
  type NotebookDeletedProperties,
  type NotebookDeleteSource,
  type NotebookEditSessionEndReason,
  type NotebookEditSessionEndedProperties,
  type NotebookEditSessionSource,
  type NotebookEditSessionStartedProperties,
  type NotebookEntryPoint,
  type NotebookExportedProperties,
  type NotebookExportDestination,
  type NotebookExportPageKind,
  type NotebookExportSource,
  type NotebookIncidentAction,
  type NotebookIncidentActionClickedProperties,
  type NotebookIncidentActionCompletedProperties,
  type NotebookLeavePromptReason,
  type NotebookLeavePromptResolution,
  type NotebookLeavePromptResolvedProperties,
  type NotebookLinkCopiedProperties,
  type NotebookMarkdownSourceModeToggledProperties,
  type NotebookLinkCopySource,
  type NotebookListFilteredProperties,
  type NotebookListFilterState,
  type NotebookListFilterType,
  type NotebookLoadedProperties,
  type NotebookLoadSource,
  type NotebookNewStartedProperties,
  type NotebookViewOnlyChangesResolution,
  type NotebookViewOnlyChangesResolvedProperties,
} from './types';

/** @owner sharing-squad */
const createNotebookEvent = defineFeatureEvents('grafana', 'notebook', {
  /** Version of the event schema, used to handle breaking changes in the properties contract. */
  schema_version: 1,
});

/** Fired once per navigation that actually renders a notebook: a fresh fetch or a cache hit. */
const createLoadedEvent = createNotebookEvent<NotebookLoadedProperties>('loaded');

/** Fired when the blank notebook route opens, so nothing exists yet: pairs with `created` to give the abandonment rate. */
const createNewStartedEvent = createNotebookEvent<NotebookNewStartedProperties>('new_started');

/** Fired when edit mode begins. Pairs with `edit_session_ended` for the length and the totals. */
const createEditSessionStartedEvent = createNotebookEvent<NotebookEditSessionStartedProperties>('edit_session_started');

/**
 * Fired when edit mode ends. Carries how long the session ran, how much was edited, and the shape
 * the notebook was left in. Save outcomes are not here: they are reported by `autosave_failed` at
 * the moment they happen, which this event cannot do because it fires while a save is still open.
 */
const createEditSessionEndedEvent = createNotebookEvent<NotebookEditSessionEndedProperties>('edit_session_ended');

/** Fired the moment a notebook first exists: autosave's first write, or the add-panel modal's create route. */
const createCreatedEvent = createNotebookEvent<NotebookCreatedProperties>('created');

/** Fired once a delete has actually landed, from either the list row menu or the notebook's own toolbar. */
const createDeletedEvent = createNotebookEvent<NotebookDeletedProperties>('deleted');

/**
 * Fired for each cell added through "Add to notebook", from Explore, a dashboard or a plugin: a panel,
 * or the markdown a chat answer brings with it. A cell added from inside the notebook is counted on
 * `edit_session_ended` instead. An add into a notebook that is open lands in both.
 */
const createCellAddedFromAddToNotebookEvent = createNotebookEvent<NotebookCellAddedFromAddToNotebookProperties>(
  'cell_added_from_add_to_notebook'
);

/** Fired on each autosave error, never on success. A save still in flight has no outcome to report. */
const createAutosaveFailedEvent = createNotebookEvent<NotebookAutosaveFailedProperties>('autosave_failed');

/** Fired once the user answers the save-conflict prompt, whichever way: this is the choice, not the conflict. */
const createAutosaveConflictResolvedEvent =
  createNotebookEvent<NotebookAutosaveConflictResolvedProperties>('autosave_conflict_resolved');

/** Fired once an export action actually completed: a copy that landed, or a download. */
const createExportedEvent = createNotebookEvent<NotebookExportedProperties>('exported');

/** Fired once a copy-link click actually put the link on the clipboard. */
const createLinkCopiedEvent = createNotebookEvent<NotebookLinkCopiedProperties>('link_copied');

/** Fired when a text block switches between the live preview and its raw Markdown source. */
const createMarkdownSourceModeToggledEvent =
  createNotebookEvent<NotebookMarkdownSourceModeToggledProperties>('markdown_source_mode_toggled');

/** Fired when an IRM action is picked from the notebook's menu, as its form opens. */
const createIncidentActionClickedEvent =
  createNotebookEvent<NotebookIncidentActionClickedProperties>('incident_action_clicked');

/** Fired once per committed filter change on the notebooks list, as the change commits. */
const createListFilteredEvent = createNotebookEvent<NotebookListFilteredProperties>('list_filtered');

/**
 * Fired when an "Add to notebook" submit fails. Nothing was added and nothing was created.
 *
 * The successes are `cell_added_from_add_to_notebook` and `created`. `target` says which of the two
 * this attempt was aiming for.
 */
const createAddFailedEvent = createNotebookEvent<NotebookAddFailedProperties>('add_to_notebook_failed');

/** Fired when the user picks a block to insert, or duplicates one. Not for the empty block the editor keeps at the bottom, nor for Enter splitting a paragraph. */
const createBlockInsertedEvent = createNotebookEvent<NotebookBlockInsertedProperties>('block_inserted');

/** Fired once the user answers the prompt that asks before leaving a notebook autosave has not finished writing. */
const createLeavePromptResolvedEvent =
  createNotebookEvent<NotebookLeavePromptResolvedProperties>('leave_prompt_resolved');

/** Fired once the user answers the prompt about panel changes made while viewing, which edit mode asks before it starts. */
const createViewOnlyChangesResolvedEvent =
  createNotebookEvent<NotebookViewOnlyChangesResolvedProperties>('view_only_changes_resolved');

/** Fired when the user presses Retry on a failed save. */
const createAutosaveRetriedEvent = createNotebookEvent<NotebookAutosaveRetriedProperties>('autosave_retried');

/** Fired once an IRM action actually finished, as opposed to `incident_action_clicked`, which is the form opening. */
const createIncidentActionCompletedEvent =
  createNotebookEvent<NotebookIncidentActionCompletedProperties>('incident_action_completed');

/** Fired once per notebook view that has comments, when they first arrive. Not for a notebook with none, nor for one whose first comment turns up later. */
const createCommentsLoadedEvent = createNotebookEvent<NotebookCommentsLoadedProperties>('comments_loaded');

/** Fired when the add-comment button opens the box for a first comment on a cell. Pairs with `comment_thread_created` for abandonment. */
const createCommentNewThreadStartedEvent =
  createNotebookEvent<NotebookCommentNewThreadStartedProperties>('comment_new_thread_started');

/** Fired once a first comment on a cell has been saved. */
const createCommentThreadCreatedEvent =
  createNotebookEvent<NotebookCommentThreadCreatedProperties>('comment_thread_created');

/** Fired once a reply has been saved. */
const createCommentReplyPostedEvent = createNotebookEvent<NotebookCommentReplyPostedProperties>('comment_reply_posted');

/** Fired once an edit of a comment has been saved. */
const createCommentEditedEvent = createNotebookEvent<NotebookCommentEditedProperties>('comment_edited');

/** Fired once a delete has landed, of a reply or of a whole thread. */
const createCommentDeletedEvent = createNotebookEvent<NotebookCommentDeletedProperties>('comment_deleted');

/** Fired once a thread has been resolved or reopened. */
const createCommentThreadResolutionChangedEvent = createNotebookEvent<NotebookCommentThreadResolutionChangedProperties>(
  'comment_thread_resolution_changed'
);

/** Fired when the Comments pane opens in the sidebar. Not for it closing. */
const createCommentPanelOpenedEvent = createNotebookEvent<NotebookCommentPanelOpenedProperties>('comment_panel_opened');

/** Fired when a search settles, or the tab or the sort of the Comments pane changes. */
const createCommentPanelFilteredEvent =
  createNotebookEvent<NotebookCommentPanelFilteredProperties>('comment_panel_filtered');

/** Fired when a thread is picked in the Comments pane. */
const createCommentThreadSelectedEvent =
  createNotebookEvent<NotebookCommentThreadSelectedProperties>('comment_thread_selected');

/** Fired once the link to a thread has been put on the clipboard. Not the notebook's own link, which is `link_copied`. */
const createCommentLinkCopiedEvent = createNotebookEvent<NotebookCommentLinkCopiedProperties>('comment_link_copied');

/** Fired when a link to a thread is opened, whether or not it still leads anywhere. */
const createCommentLinkOpenedEvent = createNotebookEvent<NotebookCommentLinkOpenedProperties>('comment_link_opened');

/** Fired when the server or the network refuses a comment action. Nothing was saved. */
const createCommentActionFailedEvent =
  createNotebookEvent<NotebookCommentActionFailedProperties>('comment_action_failed');

/** The one panel an add or a create came with, so both events describe it the same way. */
interface AddedPanel {
  panel: PanelElement;
  /**
   * The caller passes this in. The dashboard inlines a loaded library panel on the way here, so the
   * element no longer says that it came from the library.
   */
  isLibraryPanel: boolean;
}

function addedPanelProperties({ panel, isLibraryPanel }: AddedPanel) {
  return { isLibraryPanel, ...readAddedPanelShape(panel) };
}

/**
 * Every notebook event, so a call site reads as analytics rather than as a stray helper. The wrappers
 * turn a scene into what each event sends, here and once, instead of at every place that fires one.
 */
export const NotebookAnalytics = {
  loaded(scene: NotebookScene, wasCached: boolean, embedded: boolean, source: NotebookLoadSource): void {
    createLoadedEvent({
      // Both call sites only reach this with a scene that already has a uid, so the fallback here is
      // defensive, not expected to trigger.
      notebookUid: scene.state.uid ?? '',
      ...readNotebookShape(scene),
      // The url decides the mode, not the scene. This fires while the notebook still loads, and the
      // scene only picks the mode up when the page renders it inside UrlSyncContextProvider.
      // Permission counts too: the sync refuses `?edit=true` for a reader and clears the param.
      mode: isNotebookEditUrl() && canEditNotebooks() ? 'edit' : 'view',
      wasCached,
      embedded,
      source,
    });
  },

  newStarted(source: NotebookEntryPoint): void {
    createNewStartedEvent({ source });
  },

  editSessionStarted(notebookUid: string, source: NotebookEditSessionSource): void {
    createEditSessionStartedEvent({ notebookUid, source });
  },

  editSessionEnded(scene: NotebookScene, endReason: NotebookEditSessionEndReason): void {
    createEditSessionEndedEvent({
      notebookUid: scene.state.uid ?? '',
      // Reading the totals also resets them, so the next session starts from nothing.
      ...scene.editSession.end(),
      endReason,
      ...readNotebookShape(scene),
    });
  },

  /**
   * `lockTimeRange` is given by the add-panel modal and not by the blank notebook route, which sends
   * neither it nor `target`: only an add has a target to name.
   */
  created(
    notebookUid: string,
    source: NotebookEntryPoint,
    cellCount: number,
    addedPanel?: AddedPanel,
    lockTimeRange?: boolean,
    hasText?: boolean,
    originPluginId?: string
  ): void {
    createCreatedEvent({
      notebookUid,
      source,
      cellCount,
      ...(originPluginId ? { originPluginId } : {}),
      ...(lockTimeRange === undefined ? {} : { target: NOTEBOOK_ADD_TARGET.NEW, lockTimeRange, hasText }),
      // The blank notebook route sends none of these. It creates from whatever cells exist by its
      // first save, not around one panel.
      ...(addedPanel && addedPanelProperties(addedPanel)),
    });
  },

  deleted(notebookUid: string, source: NotebookDeleteSource): void {
    createDeletedEvent({ notebookUid, source });
  },

  autosaveFailed(notebookUid: string, reason: NotebookAutosaveFailedReason, attempt: number): void {
    createAutosaveFailedEvent({ notebookUid, reason, attempt });
  },

  autosaveConflictResolved(notebookUid: string, resolution: NotebookAutosaveConflictResolution): void {
    createAutosaveConflictResolvedEvent({ notebookUid, resolution });
  },

  exported(
    notebookUid: string,
    destination: NotebookExportDestination,
    source: NotebookExportSource,
    pageKind?: NotebookExportPageKind
  ): void {
    createExportedEvent({ notebookUid, destination, source, ...(pageKind ? { pageKind } : {}) });
  },

  linkCopied(notebookUid: string, source: NotebookLinkCopySource): void {
    createLinkCopiedEvent({ notebookUid, source });
  },

  markdownSourceModeToggled(notebookUid: string, enabled: boolean): void {
    createMarkdownSourceModeToggledEvent({ notebookUid, enabled });
  },

  incidentActionClicked(notebookUid: string, action: NotebookIncidentAction): void {
    createIncidentActionClickedEvent({ notebookUid, action });
  },

  listFiltered(filterType: NotebookListFilterType, filters: NotebookListFilterState): void {
    createListFilteredEvent({ filterType, ...filters });
  },

  /** `addedPanel` is left out for a markdown cell, which has no panel to describe. */
  cellAddedFromAddToNotebook(
    notebookUid: string,
    source: NotebookEntryPoint,
    position: number,
    addedPanel: AddedPanel | undefined,
    lockTimeRange: boolean,
    hasText: boolean,
    originPluginId?: string
  ): void {
    createCellAddedFromAddToNotebookEvent({
      notebookUid,
      source,
      position,
      ...(originPluginId ? { originPluginId } : {}),
      target: NOTEBOOK_ADD_TARGET.EXISTING,
      lockTimeRange,
      hasText,
      cellType: addedPanel ? NOTEBOOK_ADDED_CELL_TYPE.PANEL : NOTEBOOK_ADDED_CELL_TYPE.MARKDOWN,
      ...(addedPanel && addedPanelProperties(addedPanel)),
    });
  },

  addToNotebookFailed(
    notebookUid: string,
    source: NotebookEntryPoint,
    target: NotebookAddTarget,
    reason: NotebookAddFailedReason,
    lockTimeRange: boolean,
    hasText: boolean,
    originPluginId?: string
  ): void {
    createAddFailedEvent({
      notebookUid,
      source,
      target,
      reason,
      lockTimeRange,
      hasText,
      ...(originPluginId ? { originPluginId } : {}),
    });
  },

  blockInserted(notebookUid: string, blockType: NotebookBlockType, via: NotebookBlockInsertVia): void {
    createBlockInsertedEvent({ notebookUid, blockType, via });
  },

  leavePromptResolved(
    notebookUid: string,
    reason: NotebookLeavePromptReason,
    resolution: NotebookLeavePromptResolution
  ): void {
    createLeavePromptResolvedEvent({ notebookUid, reason, resolution });
  },

  viewOnlyChangesResolved(
    notebookUid: string,
    resolution: NotebookViewOnlyChangesResolution,
    changedPanelCount: number
  ): void {
    createViewOnlyChangesResolvedEvent({ notebookUid, resolution, changedPanelCount });
  },

  autosaveRetried(notebookUid: string, attempt: number): void {
    createAutosaveRetriedEvent({ notebookUid, attempt });
  },

  incidentActionCompleted(notebookUid: string, action: NotebookIncidentAction): void {
    createIncidentActionCompletedEvent({ notebookUid, action });
  },

  commentsLoaded(
    notebookUid: string,
    openThreadCount: number,
    resolvedThreadCount: number,
    commentCount: number,
    canWrite: boolean
  ): void {
    createCommentsLoadedEvent({ notebookUid, openThreadCount, resolvedThreadCount, commentCount, canWrite });
  },

  commentNewThreadStarted(notebookUid: string): void {
    createCommentNewThreadStartedEvent({ notebookUid });
  },

  commentThreadCreated(notebookUid: string, length: number): void {
    createCommentThreadCreatedEvent({ notebookUid, length });
  },

  commentReplyPosted(notebookUid: string, surface: NotebookCommentSurface, length: number): void {
    createCommentReplyPostedEvent({ notebookUid, surface, length });
  },

  commentEdited(notebookUid: string, surface: NotebookCommentSurface, isRoot: boolean, length: number): void {
    createCommentEditedEvent({ notebookUid, surface, isRoot, length });
  },

  commentDeleted(notebookUid: string, surface: NotebookCommentSurface, isRoot: boolean, replyCount: number): void {
    createCommentDeletedEvent({ notebookUid, surface, isRoot, replyCount });
  },

  commentThreadResolutionChanged(
    notebookUid: string,
    surface: NotebookCommentSurface,
    resolved: boolean,
    replyCount: number,
    ageSeconds: number
  ): void {
    createCommentThreadResolutionChangedEvent({ notebookUid, surface, resolved, replyCount, ageSeconds });
  },

  commentPanelOpened(notebookUid: string, openThreadCount: number, resolvedThreadCount: number): void {
    createCommentPanelOpenedEvent({ notebookUid, openThreadCount, resolvedThreadCount });
  },

  commentPanelFiltered(
    notebookUid: string,
    filter: NotebookCommentPanelFilter,
    resultCount: number,
    detail: { value?: string; queryLength?: number } = {}
  ): void {
    createCommentPanelFilteredEvent({ notebookUid, filter, resultCount, ...detail });
  },

  commentThreadSelected(notebookUid: string, isResolved: boolean, blockDeleted: boolean): void {
    createCommentThreadSelectedEvent({ notebookUid, isResolved, blockDeleted });
  },

  commentLinkCopied(notebookUid: string, surface: NotebookCommentSurface): void {
    createCommentLinkCopiedEvent({ notebookUid, surface });
  },

  commentLinkOpened(notebookUid: string, outcome: NotebookCommentLinkOutcome): void {
    createCommentLinkOpenedEvent({ notebookUid, outcome });
  },

  commentActionFailed(
    notebookUid: string,
    action: NotebookCommentAction,
    surface: NotebookCommentSurface,
    httpStatus?: number
  ): void {
    createCommentActionFailedEvent({
      notebookUid,
      action,
      surface,
      ...(httpStatus === undefined ? {} : { httpStatus }),
    });
  },
};
