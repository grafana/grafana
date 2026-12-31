import { type EventProperty } from '@grafana/runtime/unstable';

import { type NotebookBlockType } from '../scene/layout-notebook/edit/NotebookBlockTypeMenu';

// One EventProperty interface per notebook event, plus the property groups that several events send.
//
// Share a group when one reader in shape.ts computes it in one go, and every event means the same
// thing by it. Keep a property on each event when its meaning changes per event, like notebookUid.
//
// The groups extend EventProperty because the define-feature-events rule asks that of every
// interface here. A reader in shape.ts can then return a group as it is.

/** What a notebook held when the event fired, as readNotebookShape computes it. */
export interface NotebookShape extends EventProperty {
  /** Cells in the notebook, excluding the trailing empty editor block. */
  cellCount: number;
  /** Panel cells among cellCount. */
  panelCount: number;
  /** Deduplicated datasource plugin IDs used by the notebook's panels. */
  datasourceTypes: string[];
  /** Cells among cellCount whose element the assistant wrote. */
  assistantCellCount: number;
  /** Cells among cellCount with real content: markdown someone typed in, or a configured panel. */
  nonEmptyCellCount: number;
  /** Markdown cells among cellCount. */
  textCellCount: number;
  /** Code cells among cellCount. */
  codeCellCount: number;
  /** Deduplicated languages the notebook's code cells are written in. */
  codeLanguages: string[];
  /** Panels among panelCount that have at least one real query configured. */
  configuredPanelCount: number;
  /** Distinct datasource types among datasourceTypes. */
  datasourceCount: number;
}

/** What the added panel says about itself, as readAddedPanelShape reads it off the spec. */
export interface AddedPanelShape extends EventProperty {
  /** The panel's visualization plugin ID. Empty when only a library panel reference was stored. */
  panelType: string;
  /** Deduplicated datasource plugin IDs across the panel's queries. */
  datasourceTypes: string[];
  /** Queries on the panel, including the ones that are hidden. */
  queryCount: number;
}

/**
 * What an event says about the added panel. The spec answers the first three.
 *
 * The caller passes isLibraryPanel in. The dashboard inlines a loaded library panel before we store
 * it, so the stored element cannot answer that one.
 */
interface AddedPanelProperties extends EventProperty, AddedPanelShape {
  /** Whether the panel came from the library. The notebook stores it inlined, so library edits stop reaching it. */
  isLibraryPanel: boolean;
}

export interface NotebookLoadedProperties extends EventProperty, NotebookShape {
  /** Identifier and join key for this notebook. Never the title, see the decisions doc. */
  notebookUid: string;
  /**
   * Whether the url opened the notebook in edit mode. A toggle later in the session does not change
   * it. An embedded host has no notebook url, so this is always `view` there, and edit mode shows up
   * on `edit_session_started`.
   */
  mode: 'view' | 'edit';
  /** Whether this load came from the page's in-memory scene cache instead of a fetch. */
  wasCached: boolean;
  /** Whether a host other than the notebook route is showing this notebook, such as the Assistant canvas. */
  embedded: boolean;
  /** Where the reader came from. `direct` when the link carried no source: a pasted link, a reload, the nav menu. */
  source: NotebookLoadSource;
}

/**
 * Where a notebook page was opened from, read off the `source` param the in-app links carry. The
 * names match `NOTEBOOK_ENTRY_POINT` where the surface is the same one. `DIRECT` is everything that
 * says nothing: the param is only ever added by the links listed here, and it is cleaned off the url
 * once read.
 */
export const NOTEBOOK_LOAD_SOURCE = {
  NOTEBOOK_LIST: 'notebook_list',
  EXPLORE: 'explore',
  DASHBOARD_PANEL: 'dashboard_panel',
  PLUGIN: 'plugin',
  DIRECT: 'direct',
} as const;

export type NotebookLoadSource = (typeof NOTEBOOK_LOAD_SOURCE)[keyof typeof NOTEBOOK_LOAD_SOURCE];

/**
 * The surface a notebook came from, for every event that has to name one. `EXPLORE`,
 * `DASHBOARD_PANEL`, and `PLUGIN` are the callers of the add-panel modal, which creates a notebook
 * outright instead of opening a blank one, so only `created` sends them. `ASSISTANT` and `WORKSPACE`
 * are sent by the Grafana Assistant app on `created`, for notebooks it creates itself.
 */
export const NOTEBOOK_ENTRY_POINT = {
  NOTEBOOK_LIST: 'notebook_list',
  COMMAND_PALETTE: 'command_palette',
  QUICK_ADD: 'quick_add',
  EXPLORE: 'explore',
  DASHBOARD_PANEL: 'dashboard_panel',
  PLUGIN: 'plugin',
  ASSISTANT: 'assistant',
  WORKSPACE: 'workspace',
} as const;

export type NotebookEntryPoint = (typeof NOTEBOOK_ENTRY_POINT)[keyof typeof NOTEBOOK_ENTRY_POINT];

/**
 * How an edit session began. `TOGGLE` is the Edit control inside an open notebook. `NAVIGATION` is
 * an arrival at `?edit=true`, such as the list's Edit action, a pasted link, or a reload. `NEW` is
 * a notebook with no uid yet. It wins over the other two: a notebook that does not exist yet is
 * the more useful fact. `ASSISTANT` is the mutation API rewriting the open document, same as
 * DashboardScene's own `'assistant'` edit source. `PAGE_RESTORE` is the browser bringing back a page
 * it kept in the back/forward cache after `pagehide` had ended the session: the notebook is still in
 * edit mode, so a new session starts, and its end pairs with it.
 */
export const NOTEBOOK_EDIT_SESSION_SOURCE = {
  TOGGLE: 'toggle',
  NAVIGATION: 'navigation',
  NEW: 'new',
  ASSISTANT: 'assistant',
  ADD_TO_NOTEBOOK: 'add_to_notebook',
  PAGE_RESTORE: 'page_restore',
} as const;

export type NotebookEditSessionSource =
  (typeof NOTEBOOK_EDIT_SESSION_SOURCE)[keyof typeof NOTEBOOK_EDIT_SESSION_SOURCE];

export interface NotebookEditSessionStartedProperties extends EventProperty {
  /** Identifier and join key for this notebook. Empty for a notebook that has no uid yet. */
  notebookUid: string;
  /** How this edit session began. */
  source: NotebookEditSessionSource;
}

/**
 * How an edit session ended. `TOGGLE` covers the Edit control turning edit mode off and the url
 * losing `?edit=true` while the notebook stays open. `NAVIGATION` is the notebook page itself
 * being torn down inside the app while a session was still open, such as navigating away or going
 * back. `PAGE_HIDE` is the browser page going away with the session still open, such as closing the
 * tab or reloading: nothing inside the app tears down then, so it is reported from `pagehide`. A page
 * the browser keeps for Back comes back in edit mode and starts a new session, `page_restore`.
 */
export const NOTEBOOK_EDIT_SESSION_END_REASON = {
  TOGGLE: 'toggle',
  NAVIGATION: 'navigation',
  PAGE_HIDE: 'page_hide',
} as const;

export type NotebookEditSessionEndReason =
  (typeof NOTEBOOK_EDIT_SESSION_END_REASON)[keyof typeof NOTEBOOK_EDIT_SESSION_END_REASON];

export interface NotebookEditSessionEndedProperties extends EventProperty, NotebookShape {
  /** Identifier and join key for this notebook. Empty for a session that ended before autosave created one. */
  notebookUid: string;
  /**
   * How long the session ran, from entering edit mode to leaving it. Wall-clock: it includes time
   * the notebook sat in edit mode untouched, whatever the session's `source`.
   */
  durationMs: number;
  /**
   * Edits recorded during the session. An edit rolled back before it stood is not counted. A whole-
   * document write by the assistant is one edit.
   */
  editCount: number;
  /**
   * Cells inserted during the session, by any gesture. Counts an insert that was later undone, and a
   * panel sent by "Add to notebook" while the notebook is open. A whole-document write by the assistant
   * is not counted here, so it undercounts for a session the assistant wrote into.
   */
  cellsAdded: number;
  /** Cells deleted during the session. Counts a delete that was later undone. */
  cellsRemoved: number;
  /** Cells reordered during the session. */
  cellsMoved: number;
  /** Undo steps taken during the session. A held key repeats, so this counts steps, not gestures. */
  undoCount: number;
  /** Redo steps taken during the session, counted the same way as undoCount. */
  redoCount: number;
  /** Whether the time range moved during the session, by any control. */
  timeRangeChanged: boolean;
  /** Whether any cell's own time range override changed during the session. */
  cellTimeRangeChanged: boolean;
  /** How the session ended. */
  endReason: NotebookEditSessionEndReason;
}

export interface NotebookNewStartedProperties extends EventProperty {
  /** Which surface the new notebook was started from. */
  source: NotebookEntryPoint;
}

export const NOTEBOOK_DUPLICATE_SOURCE = {
  NOTEBOOK_LIST: 'notebook_list',
  NOTEBOOK_TOOLBAR: 'notebook_toolbar',
} as const;

export type NotebookDuplicateSource = (typeof NOTEBOOK_DUPLICATE_SOURCE)[keyof typeof NOTEBOOK_DUPLICATE_SOURCE];

export interface NotebookCreatedProperties extends EventProperty, Partial<AddedPanelProperties> {
  /** App that invoked the exposed form; absent for core entry points or unavailable caller context. */
  originPluginId?: string;
  /** Identifier and join key for this notebook. */
  notebookUid: string;
  /** Which surface the notebook was created from. */
  source: NotebookEntryPoint | NotebookDuplicateSource;
  /** Cells in the notebook at the moment it was created, excluding the trailing empty editor block. */
  cellCount: number;
  /** Set when a successfully created notebook is a copy of an existing one. */
  creation_method?: 'duplicate';
  /** `new` when the add-panel modal created it. Left off for a blank notebook, which was not an add. */
  target?: NotebookAddTarget;
  /** Whether the add-panel modal pinned the panel to the time range it was sent with. Left off with `target`. */
  lockTimeRange?: boolean;
  /** Whether the person typed text in the add-panel modal, added as a text block above the panel. Left off with `target`. */
  hasText?: boolean;
}

/**
 * The surface a delete was confirmed on. `NOTEBOOK_LIST` is spelled as it is in
 * `NOTEBOOK_ENTRY_POINT`, so one page reads the same across events. The two lists still differ:
 * explore can create a notebook but not delete one, and a toolbar can delete one but not create it.
 */
export const NOTEBOOK_DELETE_SOURCE = {
  NOTEBOOK_LIST: 'notebook_list',
  NOTEBOOK_TOOLBAR: 'notebook_toolbar',
} as const;

export type NotebookDeleteSource = (typeof NOTEBOOK_DELETE_SOURCE)[keyof typeof NOTEBOOK_DELETE_SOURCE];

/**
 * Where an export happened. Spelled the same way NOTEBOOK_DELETE_SOURCE is, so a surface reads the
 * same across every notebook event that names one. NOTEBOOK_AUTOSAVE_FAILED_REASON and
 * NOTEBOOK_ADD_FAILED_REASON already share values the same way.
 */
export const NOTEBOOK_EXPORT_SOURCE = {
  NOTEBOOK_LIST: 'notebook_list',
  NOTEBOOK_TOOLBAR: 'notebook_toolbar',
} as const;

export type NotebookExportSource = (typeof NOTEBOOK_EXPORT_SOURCE)[keyof typeof NOTEBOOK_EXPORT_SOURCE];

/** Where a copy-link click happened. Same two values as NOTEBOOK_EXPORT_SOURCE, for the same reason. */
export const NOTEBOOK_LINK_COPY_SOURCE = {
  NOTEBOOK_LIST: 'notebook_list',
  NOTEBOOK_TOOLBAR: 'notebook_toolbar',
} as const;

export type NotebookLinkCopySource = (typeof NOTEBOOK_LINK_COPY_SOURCE)[keyof typeof NOTEBOOK_LINK_COPY_SOURCE];

/**
 * Where an export sent the notebook. The markdown actions write the same document, so for them the
 * destination is the only thing that changes. The PDF is rendered from the saved notebook instead.
 */
export const NOTEBOOK_EXPORT_DESTINATION = {
  CLIPBOARD: 'clipboard',
  DOWNLOAD: 'download',
  // Reported once the PDF tab is pointed at the renderer. The render itself happens in that tab, so
  // this says the export started, not that a PDF came out.
  PDF: 'pdf',
  // Reported once the Assistant opens with the notebook attached. Whether a Page gets built is up to
  // the conversation that follows, which the Assistant reports on its own.
  PAGE: 'page',
} as const;

export type NotebookExportDestination = (typeof NOTEBOOK_EXPORT_DESTINATION)[keyof typeof NOTEBOOK_EXPORT_DESTINATION];

/** Which kind of Page the user asked the Assistant for, from the notebook's "Create page" menu. */
export const NOTEBOOK_EXPORT_PAGE_KIND = {
  PRESENTATION: 'presentation',
  EXEC_SUMMARY: 'exec_summary',
} as const;

export type NotebookExportPageKind = (typeof NOTEBOOK_EXPORT_PAGE_KIND)[keyof typeof NOTEBOOK_EXPORT_PAGE_KIND];

export interface NotebookExportedProperties extends EventProperty {
  /**
   * Identifier and join key for this notebook. The last `loaded` for this uid gives its size, as it
   * does for `deleted`. A list row export never opens the notebook. For those the nearest `loaded`
   * is somebody else's, and can be stale or missing.
   */
  notebookUid: string;
  /** Where this export sent the document. */
  destination: NotebookExportDestination;
  /** Which surface held the export menu. */
  source: NotebookExportSource;
  /** Set only when `destination` is `page`: the kind of Page the Assistant was asked for. */
  pageKind?: NotebookExportPageKind;
}

export interface NotebookLinkCopiedProperties extends EventProperty {
  /** Identifier and join key for this notebook. */
  notebookUid: string;
  /** Which surface held the copy-link button. */
  source: NotebookLinkCopySource;
}

/**
 * Which control narrowed the list. No `sort` value: the filter row holds these three and nothing
 * else. The table's own column headers do sort. The list remounts the table whenever a filter
 * commits, which resets that choice, so a filter event has nothing to say about it.
 */
export const NOTEBOOK_LIST_FILTER_TYPE = {
  SEARCH: 'search',
  TAG: 'tag',
  CREATED_BY_ME: 'created_by_me',
} as const;

export type NotebookListFilterType = (typeof NOTEBOOK_LIST_FILTER_TYPE)[keyof typeof NOTEBOOK_LIST_FILTER_TYPE];

/**
 * What every filter holds after a change, not only the one the reader touched. Sending all three
 * shows which filters people use at the same time.
 *
 * No `cleared` flag: `filterType` of `search` with `queryLength` 0 is a search somebody emptied.
 */
export interface NotebookListFilterState extends EventProperty {
  /**
   * Characters in the committed search, trimmed. 0 means empty. The length, never the text.
   * Named to match dashboard search.
   */
  queryLength: number;
  /** Tags selected. The count, never the names. */
  tagCount: number;
  /** Whether the created-by-me box is on. */
  createdByMe: boolean;
}

/**
 * One committed change to the list's filters. The search box waits for a pause in typing, so a
 * search here is one somebody finished, not one keystroke.
 *
 * Says that somebody filtered, not what they found. A count would have to wait for the results.
 */
export interface NotebookListFilteredProperties extends EventProperty, NotebookListFilterState {
  /** Which control the reader changed. */
  filterType: NotebookListFilterType;
}

export interface NotebookDeletedProperties extends EventProperty {
  /**
   * Identifier and join key for this notebook. The last `loaded` for this uid gives its size, and the
   * `created` for this uid gives how long it survived.
   */
  notebookUid: string;
  /** Which surface the delete was confirmed on. */
  source: NotebookDeleteSource;
}

/**
 * Why an autosave attempt failed. `build_failed` means autosave could not assemble the spec, so it
 * sent no request. `conflict` means someone else saved the notebook first. `write_failed` covers
 * every other failed request, either the create or the update.
 */
export const NOTEBOOK_AUTOSAVE_FAILED_REASON = {
  BUILD_FAILED: 'build_failed',
  CONFLICT: 'conflict',
  WRITE_FAILED: 'write_failed',
} as const;

export type NotebookAutosaveFailedReason =
  (typeof NOTEBOOK_AUTOSAVE_FAILED_REASON)[keyof typeof NOTEBOOK_AUTOSAVE_FAILED_REASON];

/** What kind of cell "Add to notebook" appended. A chat answer can bring text next to its panels. */
export const NOTEBOOK_ADDED_CELL_TYPE = {
  PANEL: 'panel',
  MARKDOWN: 'markdown',
} as const;

type NotebookAddedCellType = (typeof NOTEBOOK_ADDED_CELL_TYPE)[keyof typeof NOTEBOOK_ADDED_CELL_TYPE];

/**
 * A cell added through the "Add to notebook" option. A cell added from inside the notebook, by its own
 * controls, is counted on `edit_session_ended` instead.
 *
 * The two overlap when the target notebook is open: it enters an edit session and inserts the cell as
 * an ordinary edit, so `cellsAdded` on that session counts it as well. Do not add the two together.
 *
 * The panel properties are only there for a panel. A markdown cell has nothing to say about them.
 */
export interface NotebookCellAddedFromAddToNotebookProperties extends EventProperty, Partial<AddedPanelProperties> {
  /** App that invoked the exposed form; absent for core entry points or unavailable caller context. */
  originPluginId?: string;
  /** Identifier and join key for this notebook. */
  notebookUid: string;
  /** Whether the appended cell is a panel or markdown. */
  cellType: NotebookAddedCellType;
  /** Which surface the panel was sent from. */
  source: NotebookEntryPoint;
  /** Where the panel landed, counting from 0. Doubles as the notebook's size before the add. */
  position: number;
  /** Always `existing`: a cell added to a notebook that was just created is counted on `created`. */
  target: NotebookAddTarget;
  /** Whether the add-panel modal pinned the panel to the time range it was sent with. */
  lockTimeRange: boolean;
  /**
   * Whether the person typed text in the add-panel modal. That text is not reported as a cell of its own
   * (it is added as a text block above the panel), so this is how its use is counted.
   */
  hasText: boolean;
}

export interface NotebookAutosaveFailedProperties extends EventProperty {
  /** Identifier and join key for this notebook. Empty for a notebook that has no uid yet. */
  notebookUid: string;
  /** Why the attempt failed. */
  reason: NotebookAutosaveFailedReason;
  /** Failures in a row for this notebook since the last save that landed. */
  attempt: number;
}

/**
 * How the user answered the "someone else has updated this notebook" prompt. `overwrite` writes the
 * current content over theirs; `cancel` covers every way of not confirming (the Cancel button, the
 * close button, Escape), since none of them says anything more specific than "not this".
 */
export const NOTEBOOK_AUTOSAVE_CONFLICT_RESOLUTION = {
  OVERWRITE: 'overwrite',
  CANCEL: 'cancel',
} as const;

export type NotebookAutosaveConflictResolution =
  (typeof NOTEBOOK_AUTOSAVE_CONFLICT_RESOLUTION)[keyof typeof NOTEBOOK_AUTOSAVE_CONFLICT_RESOLUTION];

export interface NotebookAutosaveConflictResolvedProperties extends EventProperty {
  /** Identifier and join key for this notebook. */
  notebookUid: string;
  /** Which way the user answered. */
  resolution: NotebookAutosaveConflictResolution;
}

/** Where the panel was headed. Either a notebook the user picked, or one the same submit creates. */
export const NOTEBOOK_ADD_TARGET = {
  NEW: 'new',
  EXISTING: 'existing',
} as const;

export type NotebookAddTarget = (typeof NOTEBOOK_ADD_TARGET)[keyof typeof NOTEBOOK_ADD_TARGET];

/**
 * Why an "Add to notebook" attempt failed.
 *
 * `build_failed`: the panel could not be turned into a spec, so nothing was sent.
 * `conflict`: someone else changed the notebook first. A retry fixes this one.
 * `write_failed`: every other failed request.
 *
 * The two shared names match `NOTEBOOK_AUTOSAVE_FAILED_REASON`, so both write paths read the same.
 */
export const NOTEBOOK_ADD_FAILED_REASON = {
  BUILD_FAILED: 'build_failed',
  CONFLICT: 'conflict',
  WRITE_FAILED: 'write_failed',
} as const;

export type NotebookAddFailedReason = (typeof NOTEBOOK_ADD_FAILED_REASON)[keyof typeof NOTEBOOK_ADD_FAILED_REASON];

export interface NotebookAddFailedProperties extends EventProperty {
  /** App that invoked the exposed form; absent for core entry points or unavailable caller context. */
  originPluginId?: string;
  /** Identifier and join key for the target notebook. Empty when the submit was creating one. */
  notebookUid: string;
  /** Which surface the panel was sent from. */
  source: NotebookEntryPoint;
  /** Whether the panel was headed for a new notebook or one that already existed. */
  target: NotebookAddTarget;
  /** Why the attempt failed. */
  reason: NotebookAddFailedReason;
  /** Whether the add-panel modal pinned the panel to the time range it was sent with. */
  lockTimeRange: boolean;
  /** Whether the person had typed text in the add-panel modal. */
  hasText: boolean;
}

export const NOTEBOOK_INCIDENT_ACTION = {
  DECLARE: 'declare',
  ATTACH: 'attach',
} as const;

export type NotebookIncidentAction = (typeof NOTEBOOK_INCIDENT_ACTION)[keyof typeof NOTEBOOK_INCIDENT_ACTION];

export interface NotebookIncidentActionClickedProperties extends EventProperty {
  /** Identifier and join key for this notebook. */
  notebookUid: string;
  /** Which IRM action was picked: declaring an incident, or attaching to an existing one. */
  action: NotebookIncidentAction;
}

/**
 * How a block came to be inserted. `PLUS_MENU` is the add button above a cell, `FOOTER` the buttons
 * under the last one, `SLASH_MENU` a "/" typed into an empty paragraph, and `DUPLICATE` the cell's own
 * duplicate action. Enter splitting a paragraph and the empty block the editor keeps at the bottom are
 * not insertions anybody chose, so they send nothing.
 */
export const NOTEBOOK_BLOCK_INSERT_VIA = {
  PLUS_MENU: 'plus_menu',
  FOOTER: 'footer',
  SLASH_MENU: 'slash_menu',
  DUPLICATE: 'duplicate',
} as const;

export type NotebookBlockInsertVia = (typeof NOTEBOOK_BLOCK_INSERT_VIA)[keyof typeof NOTEBOOK_BLOCK_INSERT_VIA];

export interface NotebookBlockInsertedProperties extends EventProperty {
  /** Identifier and join key for this notebook. Empty for one that has no uid yet. */
  notebookUid: string;
  /** Which block was inserted. A duplicated cell is described by the block it comes to. */
  blockType: NotebookBlockType;
  /** Which control inserted it. */
  via: NotebookBlockInsertVia;
}

/**
 * Why the leave prompt came up. `saving` is a notebook whose last changes autosave has not finished
 * writing. `conflict` is one whose changes could not be saved because somebody else saved first.
 */
export const NOTEBOOK_LEAVE_PROMPT_REASON = {
  SAVING: 'saving',
  CONFLICT: 'conflict',
} as const;

export type NotebookLeavePromptReason =
  (typeof NOTEBOOK_LEAVE_PROMPT_REASON)[keyof typeof NOTEBOOK_LEAVE_PROMPT_REASON];

/**
 * How the user answered the leave prompt. `stay` covers every way of not confirming, the Stay
 * button, the close button and Escape. The browser's own prompt on a reload or a closed tab is not
 * here: the page gives no way to read the answer.
 */
export const NOTEBOOK_LEAVE_PROMPT_RESOLUTION = {
  LEAVE: 'leave',
  STAY: 'stay',
} as const;

export type NotebookLeavePromptResolution =
  (typeof NOTEBOOK_LEAVE_PROMPT_RESOLUTION)[keyof typeof NOTEBOOK_LEAVE_PROMPT_RESOLUTION];

export interface NotebookLeavePromptResolvedProperties extends EventProperty {
  /** Identifier and join key for this notebook. */
  notebookUid: string;
  /** Why the prompt came up. */
  reason: NotebookLeavePromptReason;
  /** Which way the user answered. */
  resolution: NotebookLeavePromptResolution;
}

/**
 * How the user answered the "unsaved panel changes" prompt that edit mode asks before it starts.
 * `discard` throws the changes away, `keep` carries them into the edit session, and `cancel` covers
 * every way of not confirming and leaves the notebook as a read.
 */
export const NOTEBOOK_VIEW_ONLY_CHANGES_RESOLUTION = {
  DISCARD: 'discard',
  KEEP: 'keep',
  CANCEL: 'cancel',
} as const;

export type NotebookViewOnlyChangesResolution =
  (typeof NOTEBOOK_VIEW_ONLY_CHANGES_RESOLUTION)[keyof typeof NOTEBOOK_VIEW_ONLY_CHANGES_RESOLUTION];

export interface NotebookViewOnlyChangesResolvedProperties extends EventProperty {
  /** Identifier and join key for this notebook. */
  notebookUid: string;
  /** Which way the user answered. */
  resolution: NotebookViewOnlyChangesResolution;
  /** Panels the reader had changed while viewing, which is what the prompt was about. */
  changedPanelCount: number;
}

export interface NotebookAutosaveRetriedProperties extends EventProperty {
  /** Identifier and join key for this notebook. Empty for a notebook that has no uid yet. */
  notebookUid: string;
  /** Failures in a row for this notebook when the Retry button was pressed. */
  attempt: number;
}

export interface NotebookIncidentActionCompletedProperties extends EventProperty {
  /** Identifier and join key for this notebook. */
  notebookUid: string;
  /**
   * Which IRM action finished. Only `attach` is sent today: IRM's declare form gives the notebook no
   * callback for the incident being created, only for it closing.
   */
  action: NotebookIncidentAction;
}

/** Where a comment action happened: the box floating beside a cell, or the Comments pane in the sidebar. */
const NOTEBOOK_COMMENT_SURFACE = {
  BOX: 'box',
  PANEL: 'panel',
} as const;

export type NotebookCommentSurface = (typeof NOTEBOOK_COMMENT_SURFACE)[keyof typeof NOTEBOOK_COMMENT_SURFACE];

/** What a comment mutation was trying to do. `resolve` and `reopen` change the state of a whole thread. */
const NOTEBOOK_COMMENT_ACTION = {
  CREATE: 'create',
  REPLY: 'reply',
  EDIT: 'edit',
  DELETE: 'delete',
  RESOLVE: 'resolve',
  REOPEN: 'reopen',
} as const;

export type NotebookCommentAction = (typeof NOTEBOOK_COMMENT_ACTION)[keyof typeof NOTEBOOK_COMMENT_ACTION];

/** Which control of the Comments pane changed what it lists. */
const NOTEBOOK_COMMENT_PANEL_FILTER = {
  SEARCH: 'search',
  TAB: 'tab',
  SORT: 'sort',
} as const;

export type NotebookCommentPanelFilter =
  (typeof NOTEBOOK_COMMENT_PANEL_FILTER)[keyof typeof NOTEBOOK_COMMENT_PANEL_FILTER];

/**
 * What became of a `?comment=` link when it was opened. `resolved_thread` is a comment that exists but whose
 * thread is resolved, so no box shows it; `not_found` covers a deleted comment and one that never existed.
 */
const NOTEBOOK_COMMENT_LINK_OUTCOME = {
  OPENED: 'opened',
  RESOLVED_THREAD: 'resolved_thread',
  NOT_FOUND: 'not_found',
} as const;

export type NotebookCommentLinkOutcome =
  (typeof NOTEBOOK_COMMENT_LINK_OUTCOME)[keyof typeof NOTEBOOK_COMMENT_LINK_OUTCOME];

// None of the comment events carries what was written: the text, who wrote it, or what was searched for.
// Lengths and counts only.

export interface NotebookCommentsLoadedProperties extends EventProperty {
  /** Identifier and join key for this notebook. */
  notebookUid: string;
  /** Threads that are not resolved. */
  openThreadCount: number;
  /** Threads that are resolved. */
  resolvedThreadCount: number;
  /** Every comment on the notebook, replies included. */
  commentCount: number;
  /** Whether the user may add comments, as opposed to only reading them. */
  canWrite: boolean;
}

export interface NotebookCommentNewThreadStartedProperties extends EventProperty {
  /** Identifier and join key for this notebook. */
  notebookUid: string;
}

export interface NotebookCommentThreadCreatedProperties extends EventProperty {
  /** Identifier and join key for this notebook. */
  notebookUid: string;
  /** Characters in the comment. */
  length: number;
}

export interface NotebookCommentReplyPostedProperties extends EventProperty {
  /** Identifier and join key for this notebook. */
  notebookUid: string;
  /** Where the reply was written. */
  surface: NotebookCommentSurface;
  /** Characters in the reply. */
  length: number;
}

export interface NotebookCommentEditedProperties extends EventProperty {
  /** Identifier and join key for this notebook. */
  notebookUid: string;
  /** Where the edit was made. */
  surface: NotebookCommentSurface;
  /** Whether the edited comment starts its thread, as opposed to being a reply. */
  isRoot: boolean;
  /** Characters in the comment after the edit. */
  length: number;
}

export interface NotebookCommentDeletedProperties extends EventProperty {
  /** Identifier and join key for this notebook. */
  notebookUid: string;
  /** Where the delete was confirmed. */
  surface: NotebookCommentSurface;
  /** Whether the deleted comment starts its thread, which takes the whole thread with it. */
  isRoot: boolean;
  /** Replies the thread had when it went with its root. 0 when a reply was deleted. */
  replyCount: number;
}

export interface NotebookCommentThreadResolutionChangedProperties extends EventProperty {
  /** Identifier and join key for this notebook. */
  notebookUid: string;
  /** Where the button was pressed. */
  surface: NotebookCommentSurface;
  /** The state the thread is in now: true when it was resolved, false when it was reopened. */
  resolved: boolean;
  /** Replies the thread has. */
  replyCount: number;
  /** Seconds from the thread being started to this change. For a resolve, the time it took to resolve. */
  ageSeconds: number;
}

export interface NotebookCommentPanelOpenedProperties extends EventProperty {
  /** Identifier and join key for this notebook. */
  notebookUid: string;
  /** Threads that are not resolved when the pane opened. */
  openThreadCount: number;
  /** Threads that are resolved when the pane opened. */
  resolvedThreadCount: number;
}

export interface NotebookCommentPanelFilteredProperties extends EventProperty {
  /** Identifier and join key for this notebook. */
  notebookUid: string;
  /** Which control changed. */
  filter: NotebookCommentPanelFilter;
  /** The tab (`open`, `resolved`) or the sort (`newest`, `oldest`, `location`) chosen. Absent for a search. */
  value?: string;
  /** Characters in the search once it settled. Absent for a tab or a sort. Never the text itself. */
  queryLength?: number;
  /** Threads the list shows after the change. */
  resultCount: number;
}

export interface NotebookCommentThreadSelectedProperties extends EventProperty {
  /** Identifier and join key for this notebook. */
  notebookUid: string;
  /** Whether the thread is resolved. */
  isResolved: boolean;
  /** Whether the cell the thread was on has since been deleted. */
  blockDeleted: boolean;
}

export interface NotebookCommentLinkCopiedProperties extends EventProperty {
  /** Identifier and join key for this notebook. */
  notebookUid: string;
  /** Where the thread's menu was opened. */
  surface: NotebookCommentSurface;
}

export interface NotebookCommentLinkOpenedProperties extends EventProperty {
  /** Identifier and join key for this notebook. */
  notebookUid: string;
  /** What the link led to. */
  outcome: NotebookCommentLinkOutcome;
}

export interface NotebookCommentActionFailedProperties extends EventProperty {
  /** Identifier and join key for this notebook. */
  notebookUid: string;
  /** What the user was trying to do. */
  action: NotebookCommentAction;
  /** Where they were doing it. */
  surface: NotebookCommentSurface;
  /** The HTTP status of the refusal, when the failure was one. Absent for a network error. */
  httpStatus?: number;
}
