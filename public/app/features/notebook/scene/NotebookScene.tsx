import { css, cx } from '@emotion/css';
import { isEqual } from 'lodash';

import { CoreApp, type DataQueryRequest } from '@grafana/data';
import { t } from '@grafana/i18n';
import { locationService } from '@grafana/runtime';
import { FlagKeys, getFeatureFlagClient } from '@grafana/runtime/internal';
import {
  behaviors,
  type CancelActivationHandler,
  type DataRequestEnricher,
  type SceneComponentProps,
  type SceneObject,
  SceneObjectBase,
  type SceneObjectState,
  SceneObjectStateChangedEvent,
  type SceneRefreshPicker,
  type SceneTimePicker,
  type SceneTimeRange,
  SceneVariableSet,
  ScopesVariable,
} from '@grafana/scenes';
import { DashboardCursorSync } from '@grafana/schema';
import { useStyles2 } from '@grafana/ui';
import { appEvents } from 'app/core/app_events';
import { ComposerOverlay } from 'app/features/dashboard-scene/composer/ComposerOverlay';
import type { ComposerSession } from 'app/features/dashboard-scene/composer/ComposerSession';
import {
  clearPendingComposerEnterRequest,
  getPendingComposerEnterTarget,
} from 'app/features/dashboard-scene/composer/composerEntryRequests';
import { type ComposerNotebookSpec } from 'app/features/dashboard-scene/composer/types';
import { createMutationClient } from 'app/features/dashboard-scene/mutation-api/clientBridge';
import { getClosestVizPanel } from 'app/features/dashboard-scene/utils/utils';
import { getPanelIdForVizPanel } from 'app/features/dashboard-scene/utils/utils-panels';
import { ShowConfirmModalEvent } from 'app/types/events';

import { CommentsProvider } from '../../comments/CommentsExtension';
import { NotebookEditSession } from '../analytics/editSession';
import { NotebookAnalytics } from '../analytics/main';
import {
  NOTEBOOK_EDIT_SESSION_END_REASON,
  NOTEBOOK_EDIT_SESSION_SOURCE,
  NOTEBOOK_VIEW_ONLY_CHANGES_RESOLUTION,
  type NotebookEditSessionEndReason,
  type NotebookEditSessionSource,
} from '../analytics/types';
import { NotebookComposerSelectionContext } from '../composer/NotebookComposerCellButton';
import { NOTEBOOK_KIND } from '../constants';
import { canEditNotebooks } from '../permissions';
import { NOTEBOOK_EDIT_PARAM } from '../urls';

import { changedCellTimeRange, changesTimeSettings, NotebookAutosave } from './NotebookAutosave';
import { NOTEBOOK_EDIT_KIND, NotebookEditHistory, type NotebookEditAction } from './NotebookEditHistory';
import { useIsNotebookEmbedded } from './NotebookEmbeddedContext';
import { PDF_PAGE_WIDTH_MM } from './NotebookPdfLayout';
import { NotebookSceneUrlSync } from './NotebookSceneUrlSync';
import { type NotebookLayoutManager } from './layout-notebook/NotebookLayoutManager';
import { claimSceneContext, releaseSceneContext } from './sceneContextStack';

export interface NotebookSceneState extends SceneObjectState {
  title: string;
  description?: string;
  tags?: string[];
  /** k8s metadata.name of the Notebook resource. */
  uid?: string;
  /** The vertical document of cells. */
  body: NotebookLayoutManager;
  timePicker: SceneTimePicker;
  refreshPicker: SceneRefreshPicker;
  overlay?: SceneObject;
  $timeRange: SceneTimeRange;
  /**
   * Whether the notebook is being edited rather than read. Runtime only — nothing is saved yet, and
   * the cells gain no real editing UI beyond becoming writable.
   */
  isEditing?: boolean;
  /**
   * A document with no Notebook resource behind it, and none to be created for it until its host
   * says so.
   *
   * Autosave is not started for one. Its ordinary behaviour with no uid is to `createNotebook` on
   * the first edit and adopt the uid, which is right for /notebooks/new — where the notebook is
   * meant to come into existence as soon as it has content — and wrong for a host holding a draft
   * nobody has chosen to save: the assistant's canvas, where a notebook is authored and edited
   * against the conversation and only becomes a resource when someone publishes it.
   *
   * Editing, undo/redo, panels and queries are unaffected; none of them need the resource to exist.
   * Only the writing is suppressed, so the host is the sole route to persistence.
   */
  isDraft?: boolean;
  /**
   * Composer is open on the notebook (see `enterComposer`). Runtime only, and never part of an edit: the
   * edit history's actions keep whatever it is when they run.
   */
  isComposing?: boolean;
  /** The selected notebook mode, even when Assistant temporarily takes control of the pointer. */
  composerEditing?: boolean;
}

type NotebookComposerSession = ComposerSession<ComposerNotebookSpec>;

// Matches CONTENT_EDIT_COALESCE_MS in NotebookLayoutManager: the same run-of-keystrokes-into-one-step
// coalescing, for the title instead of a cell's content.
const TITLE_EDIT_COALESCE_MS = 800;

interface PendingTitleEdit {
  before: string;
  after: string;
  action: NotebookEditAction;
  timer?: ReturnType<typeof setTimeout>;
}

export class NotebookScene extends SceneObjectBase<NotebookSceneState> implements DataRequestEnricher {
  public static Component = NotebookSceneRenderer;
  // Declared before `editHistory`, which is handed it: class fields initialise in order.
  public readonly editSession = new NotebookEditSession();
  public readonly editHistory = new NotebookEditHistory(this.editSession);
  private pendingTitleEdit?: PendingTitleEdit;
  // The layout manager needs to find the scene it lives in. It cannot use instanceof, because
  // importing this class would make the two files import each other, so it looks for this field.
  public readonly isNotebookScene = true;
  public readonly autosave = new NotebookAutosave(this);
  /** The Composer slot: the open session, set only while `isComposing`. */
  private composer?: NotebookComposerSession;
  private composerPointerReady = false;
  private composerCanEnterEditing = false;

  // Edit mode is reflected in the url by this handler rather than by the methods below, so the url
  // stays a projection of the state instead of a second copy of it.
  protected _urlSync = new NotebookSceneUrlSync(this);

  public constructor(state: NotebookSceneState) {
    super({
      ...state,
      // Composed in here rather than by the deserializer: scopes are runtime context, not part of
      // the notebook spec, so every NotebookScene needs them regardless of how it was built.
      $variables: state.$variables ?? buildNotebookVariables(),
      $behaviors: [
        new behaviors.CursorSync({ sync: DashboardCursorSync.Crosshair }),
        new behaviors.SceneQueryController(),
        ...(state.$behaviors ?? []),
      ],
    });

    this.addActivationHandler(() => {
      // template_srv and TimeSrv resolve variables/time for panel plugins through the global
      // scene context; without this, plugin-side interpolation silently degrades.
      claimSceneContext(this);

      // activate() only propagates to $timeRange/$variables/$data/$behaviors — the pickers are
      // Unconditionally, because whether any surface renders the controls row is its own choice, and
      // autoRefresh only starts once the picker is active. Activation is reference counted, so the
      // picker's own renderer activating it too is harmless.
      let refreshPickerDeactivation: CancelActivationHandler | undefined;
      const syncRefreshPickerActivation = (state: NotebookSceneState) => {
        refreshPickerDeactivation?.();
        refreshPickerDeactivation = state.refreshPicker.activate();
      };
      syncRefreshPickerActivation(this.state);

      // Re-run it whenever the picker itself is replaced: a whole-state swap (APPLY_NOTEBOOK_SPEC
      // rebuilds the scene from a spec) hands us a new SceneRefreshPicker that nothing has activated,
      // so a one-shot activation above would leave auto-refresh silently stopped after an edit.
      const stateSub = this.subscribeToState((newState, prevState) => {
        if (newState.refreshPicker !== prevState.refreshPicker) {
          syncRefreshPickerActivation(newState);
        }
        // Edit mode is held in two places: here, where the header reads it, and on the layout manager,
        // where the cells do. `setState` MERGES, so a whole-state swap keeps this scene's `isEditing`
        // while replacing `body` with a rebuilt one that has no edit state, and the header would keep
        // saying Editing over cells that had gone read-only. Pushing it down on every change to either
        // makes the swap safe by construction. onEnterEditMode/onExitEditMode still push it themselves,
        // so the mode also propagates before this scene is activated.
        if (newState.body !== prevState.body || newState.isEditing !== prevState.isEditing) {
          newState.body.editModeChanged?.(Boolean(newState.isEditing));
        }
        // `tags` is mirrored for the same reason and kept true the same way: this scene is what the
        // save model reads, the layout manager is what the header renders. Pushing from here rather
        // than from onTagsChange means an APPLY_NOTEBOOK_SPEC swap reaches the header too.
        if (newState.body !== prevState.body || newState.tags !== prevState.tags) {
          newState.body.setTags?.(newState.tags);
        }
        // `title` is mirrored on the same terms as `tags` above.
        if (newState.body !== prevState.body || newState.title !== prevState.title) {
          newState.body.setTitle?.(newState.title);
        }
      });

      // Only while editing. A reader moving the time range is theirs to move, and the notebook
      // deliberately does not keep it, so it is not something this session did. `start()` clears the
      // flag on the way into a session as well, but without this the flag would mean "moved since the
      // last start" rather than "moved during this session".
      const timeRangeSub = this.subscribeToEvent(SceneObjectStateChangedEvent, ({ payload }) => {
        if (!this.state.isEditing) {
          return;
        }
        if (changesTimeSettings(payload, this)) {
          this.editSession.onTimeRangeChanged();
        }
        if (changedCellTimeRange(payload, this)) {
          this.editSession.onCellTimeRangeChanged();
        }
      });

      const destroyMutationClient = createMutationClient(this, 'notebook');
      // Read once, at activation: a document does not become a draft, or stop being one, while it is
      // mounted. Its host decides that before handing it over.
      const stopAutosave = this.state.isDraft ? undefined : this.autosave.start();

      const onPageHide = () => this.endEditSession(NOTEBOOK_EDIT_SESSION_END_REASON.PAGE_HIDE);
      // A page the browser kept for Back comes back still in edit mode, with the session `pagehide`
      // ended. Composer owns Pointer editing and leaves the normal edit session inactive.
      const onPageShow = (event: PageTransitionEvent) => {
        if (event.persisted && this.state.isEditing && !this.composer && !this.editSession.isActive) {
          this.beginEditSession(NOTEBOOK_EDIT_SESSION_SOURCE.PAGE_RESTORE);
        }
      };
      window.addEventListener('pagehide', onPageHide);
      window.addEventListener('pageshow', onPageShow);

      return () => {
        // First, while autosave still runs: leaving ends Composer, which makes its one save. A request to
        // enter it that Assistant has not taken yet must not fire on whatever page comes next.
        const pendingComposerTarget = getPendingComposerEnterTarget();
        if (pendingComposerTarget?.resource === 'notebook' && pendingComposerTarget.uid === this.state.uid) {
          clearPendingComposerEnterRequest();
        }
        this.exitComposer();
        window.removeEventListener('pagehide', onPageHide);
        window.removeEventListener('pageshow', onPageShow);
        this.commitTitleEdit();
        stopAutosave?.();
        // A toggle-off already ended the session and turned isEditing back off; this only catches
        // the case where the page itself goes away while a session was still open.
        if (this.state.isEditing) {
          this.endEditSession(NOTEBOOK_EDIT_SESSION_END_REASON.NAVIGATION);
          // Edit mode has to come off with the session. The page caches this scene and hands it back
          // on the next visit, so a scene left mid-session would report a second end when someone
          // opens the notebook just to read it, and no start when they open it to edit.
          this.setState({ isEditing: false });
          this.state.body.editModeChanged?.(false);
        }
        destroyMutationClient();
        timeRangeSub.unsubscribe();
        stateSub.unsubscribe();
        refreshPickerDeactivation?.();
        releaseSceneContext(this);
      };
    });
  }

  // The assistant finds panels through this method on window.__grafanaSceneContext, as it does
  // on DashboardScene. It uses them to check that a notebook write still renders.
  public getDashboardPanels() {
    return this.state.body.getVizPanels();
  }

  public enrichDataRequest(source: SceneObject): Partial<DataQueryRequest> {
    const panel = getClosestVizPanel(source);

    return {
      // Not Unknown: that is indistinguishable from a genuinely unattributed query, and it would
      // also overwrite the 'scenes' SceneQueryRunner already sets. Not Dashboard either — that value
      // is a behavioural branch, not just a label (SqlDatasource skips its query-executed
      // interaction for it), and notebooks are not dashboards.
      app: CoreApp.Notebook,
      panelId: (panel && getPanelIdForVizPanel(panel)) ?? 0,
      panelName: panel?.state.title,
      panelPluginId: panel?.state.pluginId,
    };
  }

  /**
   * Permission is checked here rather than only where the toggle renders, so no caller — including
   * a hand-typed `?edit=true` — can force edit mode for a user without `notebooks:write`.
   */
  public onEnterEditMode = (source: NotebookEditSessionSource = NOTEBOOK_EDIT_SESSION_SOURCE.TOGGLE) => {
    if (!canEditNotebooks()) {
      return;
    }
    // Asked before editing begins, so not answering leaves the notebook where it already was.
    const changed = this.autosave.viewOnlyVizChanges();
    if (changed.length > 0) {
      this.askAboutViewOnlyChanges(changed, source);
      return;
    }

    this.startEditing(source);
  };

  /**
   * Enters edit mode for a write that comes from outside the notebook's own editing: the mutation API's
   * whole-document writes, and cells added from another surface. Skips the prompt `onEnterEditMode`
   * shows about a reader's own panel changes: a document write replaces them anyway, same as
   * `NotebookAutosave.saveDocumentChange` treats them, and an add leaves them out of what it saves.
   */
  public enterEditModeForDocumentWrite(source: NotebookEditSessionSource): void {
    if ((this.state.isEditing && !this.composer) || !canEditNotebooks()) {
      return;
    }
    this.startEditing(source);
  }

  private startEditing(source: NotebookEditSessionSource): void {
    const wasEditing = this.state.isEditing && !this.composer;

    // Before the state change, because entering edit mode is itself a state change and autosave decides
    // what to write the moment it sees one.
    if (this.composer) {
      // If a write is already in flight, Composer's save still needs its time and panel edit flags.
      this.exitComposer();
    } else {
      this.autosave.notifyEditingStarted();
    }
    this.setState({ isEditing: true });
    // Same channel DashboardScene uses to tell its layout the mode changed.
    this.state.body.editModeChanged?.(true);

    // Only when a session is actually starting. A second event would read as two sessions. And
    // start() zeroes the counters, so it would throw away the edits counted so far.
    if (!wasEditing) {
      this.beginEditSession(source);
    }
  }

  private beginEditSession(source: NotebookEditSessionSource): void {
    this.editSession.start();
    // No uid means the notebook does not exist yet. That matters more than which control the person clicked.
    const uid = this.state.uid;
    NotebookAnalytics.editSessionStarted(uid ?? '', uid ? source : NOTEBOOK_EDIT_SESSION_SOURCE.NEW);
  }

  /**
   * A session ends once, whichever of the toggle, the page being torn down and `pagehide` gets there
   * first. `pagehide` leaves edit mode on, so what follows it must not report a second end.
   */
  private endEditSession(reason: NotebookEditSessionEndReason): void {
    if (this.editSession.isActive) {
      NotebookAnalytics.editSessionEnded(this, reason);
    }
  }

  /**
   * Asks what to do about anything a reader changed, and only starts editing once they say. Only the
   * person who changed it knows whether they meant it for the notebook or for their own view.
   *
   * Laid out like the dashboard's unsaved-changes modal: discard confirms and keep is the alternative,
   * so cancel carries nothing and leaves the notebook open for reading.
   *
   * Both answers start editing first, because `notifyEditingStarted` clears what counted as edited and
   * a kept colour has to survive that.
   */
  private askAboutViewOnlyChanges(
    changed: string[],
    source: NotebookEditSessionSource,
    startEditing: () => void | boolean = () => this.startEditing(source)
  ): void {
    // Refusing produces no state change, so nothing would rewrite the url and `?edit=true` would sit
    // there claiming a mode the notebook is not in. NotebookSceneUrlSync cleans it up for the same reason.
    locationService.partial({ [NOTEBOOK_EDIT_PARAM]: null }, true);

    appEvents.publish(
      new ShowConfirmModalEvent({
        title: t('notebook.panel-changes.confirm-title', 'Unsaved panel changes'),
        text: t(
          'notebook.panel-changes.confirm-text',
          'Do you want to keep the changes you made while viewing this notebook?'
        ),
        yesText: t('notebook.panel-changes.confirm-discard', 'Discard'),
        yesButtonVariant: 'destructive',
        onConfirm: () => {
          if (startEditing() === false) {
            return;
          }
          NotebookAnalytics.viewOnlyChangesResolved(
            this.state.uid ?? '',
            NOTEBOOK_VIEW_ONLY_CHANGES_RESOLUTION.DISCARD,
            changed.length
          );
          this.autosave.discardVizChanges();
        },
        altActionText: t('notebook.panel-changes.confirm-keep', 'Keep'),
        onAltAction: () => {
          if (startEditing() === false) {
            return;
          }
          NotebookAnalytics.viewOnlyChangesResolved(
            this.state.uid ?? '',
            NOTEBOOK_VIEW_ONLY_CHANGES_RESOLUTION.KEEP,
            changed.length
          );
          this.autosave.keepVizChanges(changed);
        },
        noText: t('notebook.panel-changes.confirm-cancel', 'Cancel'),
        // The Cancel button, the close button and Escape all land here: none says more than "not this".
        onDismiss: () => {
          NotebookAnalytics.viewOnlyChangesResolved(
            this.state.uid ?? '',
            NOTEBOOK_VIEW_ONLY_CHANGES_RESOLUTION.CANCEL,
            changed.length
          );
        },
      })
    );
  }

  public onExitEditMode = () => {
    // Read before the state change below, which is itself what turns this false.
    const wasEditing = this.state.isEditing;

    this.state.body.commitPendingEdits();
    this.commitTitleEdit();
    this.setState({ isEditing: false });
    this.state.body.editModeChanged?.(false);
    // Leaving edit mode is a natural save point, and it is where changes stop counting. Without this, a
    // save still waiting on the debounce would sit there until the page unmounts.
    this.autosave.flush();

    // Only when a session was actually open. Otherwise a call that turns out to be a no-op (already
    // in view mode) would still end a session that never started.
    if (wasEditing) {
      this.endEditSession(NOTEBOOK_EDIT_SESSION_END_REASON.TOGGLE);
    }
  };

  /**
   * The scene stays the single writer for tags — it is what transformNotebookSceneToSaveModel reads.
   * The layout manager's copy is refreshed by the subscription above, so the two cannot drift.
   *
   * Recorded on editHistory like a cell edit, so an accidental tag add/remove is undoable. TagFilter
   * is used with isClearable={false} and no bulk-clear control, so every call here already represents
   * exactly one add or one remove — unlike cell content, there is nothing to coalesce.
   */
  public onTagsChange = (tags: string[]) => {
    const previous = this.state.tags ?? [];
    if (isEqual(previous, tags)) {
      return;
    }

    // Closes out any cell or title edit still coalescing, so it lands as its own undo step under
    // this one instead of being interrupted by it.
    this.state.body.commitPendingEdits();
    this.commitTitleEdit();

    this.editHistory.execute({
      label:
        tags.length > previous.length
          ? t('notebooks.history.add-tag', 'Add tag')
          : t('notebooks.history.remove-tag', 'Remove tag'),
      kind: NOTEBOOK_EDIT_KIND.TAGS,
      perform: () => this.setState({ tags }),
      undo: () => this.setState({ tags: previous }),
    });
  };

  /**
   * Single writer for the title, on the same terms as onTagsChange above — including being
   * recorded on editHistory. Without that, a rename made after an assistant write would be
   * invisible to the undo stack, and undoing that write (which restores the whole prior state)
   * would silently discard the rename instead of being undone itself first. Nothing persists it
   * here: the save model reads this state, and autosave writes on any change made while editing.
   *
   * NotebookTitleEditor reports every keystroke, not just the closing one (edit mode can be left
   * without a blur), so a run of keystrokes coalesces into one undo step the same way cell content
   * typing does (NotebookLayoutManager.setCellContent) — otherwise undo would walk a rename back
   * one character at a time instead of reverting it as a whole.
   */
  public onTitleChange = (title: string) => {
    const previous = this.state.title;
    if (previous === title) {
      return;
    }

    // Closes out any cell edit still coalescing, so it lands as its own undo step under this one
    // instead of being interrupted by it.
    this.state.body.commitPendingEdits();

    const pending = this.pendingTitleEdit;
    if (pending) {
      this.extendTitleEdit(pending, title);
    } else {
      this.startTitleEdit(previous, title);
    }
  };

  private startTitleEdit(before: string, title: string): void {
    // perform and undo read `edit` when they run, not now — see NotebookLayoutManager's
    // startContentEdit for why: extendTitleEdit keeps changing `after` while typing continues.
    const edit: PendingTitleEdit = {
      before,
      after: title,
      action: {
        label: t('notebooks.history.rename', 'Rename notebook'),
        kind: NOTEBOOK_EDIT_KIND.TITLE,
        perform: () => {
          this.finishTitleEdit(edit);
          this.setState({ title: edit.after });
        },
        undo: () => {
          this.finishTitleEdit(edit);
          this.setState({ title: edit.before });
        },
      },
    };

    this.pendingTitleEdit = edit;
    this.setState({ title });
    this.editHistory.record(edit.action);
    this.scheduleTitleEditCommit(edit);
  }

  private extendTitleEdit(edit: PendingTitleEdit, title: string): void {
    this.setState({ title });
    edit.after = title;

    if (edit.before === edit.after) {
      this.editHistory.discard(edit.action);
      this.finishTitleEdit(edit);
      return;
    }

    this.scheduleTitleEditCommit(edit);
  }

  private scheduleTitleEditCommit(edit: PendingTitleEdit): void {
    clearTimeout(edit.timer);
    edit.timer = setTimeout(() => this.finishTitleEdit(edit), TITLE_EDIT_COALESCE_MS);
  }

  private finishTitleEdit(edit: PendingTitleEdit): void {
    clearTimeout(edit.timer);
    if (this.pendingTitleEdit === edit) {
      this.pendingTitleEdit = undefined;
    }
  }

  // Left open underneath another action, a later keystroke would mutate this now-buried edit
  // instead of extending the live one, and editHistory.discard (which only acts on the top of the
  // stack) would fail to drop it.
  public commitTitleEdit(): void {
    if (this.pendingTitleEdit) {
      this.finishTitleEdit(this.pendingTitleEdit);
    }
  }

  /**
   * Opens the Composer slot for `session`. Pointer can show the normal edit controls without starting
   * a separate editing session. Autosave holds both manual and Assistant edits until `exitComposer`.
   * Leaves normal edit mode first, which saves what was typed there.
   */
  public enterComposer(session: NotebookComposerSession): boolean {
    if (this.composer || !this.isActive || !canEditNotebooks() || !this.state.uid || this.state.isDraft) {
      return false;
    }
    const editing = Boolean(this.state.isEditing);
    if (editing) {
      this.onExitEditMode();
    }
    this.composer = session;
    this.composerCanEnterEditing = !editing;
    this.autosave.suspend();
    this.setState({ isComposing: true, composerEditing: editing });
    return true;
  }

  public setComposerEditing(editing: boolean): void {
    const session = this.composer;
    if (!session || editing === this.state.composerEditing || (editing && !canEditNotebooks())) {
      return;
    }

    if (!editing) {
      this.composerCanEnterEditing = false;
    }

    const changed = editing ? this.autosave.viewOnlyVizChanges() : [];
    if (changed.length) {
      this.askAboutViewOnlyChanges(changed, NOTEBOOK_EDIT_SESSION_SOURCE.TOGGLE, () => {
        if (session !== this.composer || !canEditNotebooks()) {
          return false;
        }
        this.updateComposerEditing(true);
        return true;
      });
      return;
    }

    this.updateComposerEditing(editing);
  }

  public onComposerDocumentChanged(session: NotebookComposerSession): void {
    if (this.composer !== session || !this.composerCanEnterEditing || !canEditNotebooks()) {
      return;
    }

    this.composerCanEnterEditing = false;
    this.updateComposerEditing(true);
  }

  public setComposerPointerEditing(session: NotebookComposerSession, pointerReady: boolean): void {
    if (this.composer !== session) {
      return;
    }
    this.composerPointerReady = pointerReady;
    this.updateComposerEditing(Boolean(this.state.composerEditing));
  }

  private updateComposerEditing(composerEditing: boolean): void {
    const isEditing = composerEditing && this.composerPointerReady && canEditNotebooks();
    if (this.state.isEditing && !isEditing) {
      this.state.body.commitPendingEdits();
      this.commitTitleEdit();
    }
    if (this.state.composerEditing !== composerEditing || Boolean(this.state.isEditing) !== isEditing) {
      this.setState({ composerEditing, isEditing });
    }
  }

  /** Closes the Composer slot. The session then resumes autosave, which writes what it held back. */
  public exitComposer({ restoreEditing = false }: { restoreEditing?: boolean } = {}): void {
    const session = this.composer;
    if (!session) {
      return;
    }
    const resumeEditing = restoreEditing && this.state.composerEditing && this.isActive && canEditNotebooks();
    this.setComposerPointerEditing(session, false);
    this.composer = undefined;
    this.setState({ isComposing: false, composerEditing: undefined, isEditing: Boolean(resumeEditing) });
    if (resumeEditing) {
      this.beginEditSession(NOTEBOOK_EDIT_SESSION_SOURCE.TOGGLE);
    }
    // Restore the edit controls before closing so their state changes are included in the held save.
    session.close();
  }

  public getComposerSession(): NotebookComposerSession | undefined {
    return this.composer;
  }

  public showModal(modal: SceneObject) {
    this.setState({ overlay: modal });
  }

  public closeModal() {
    this.setState({ overlay: undefined });
  }
}

/**
 * A notebook's only scene variable is the scopes one, and only when scopes are on.
 *
 * SceneQueryRunner reads scopes off the graph (sceneGraph.getScopes -> lookupVariable('__scopes')),
 * so a notebook without this variable runs its queries unscoped while the same panels on a
 * dashboard are scoped. The variable is also what enables the scope selector at all: its
 * setContext calls ScopesContext.setEnabled.
 *
 * No publicDashboardAccessToken guard, unlike the dashboard transform: that token is only set by
 * middleware on the /public-dashboards/:accessToken routes, which never render a notebook.
 */
function buildNotebookVariables(): SceneVariableSet | undefined {
  if (!getFeatureFlagClient().getBooleanValue(FlagKeys.ScopeFilters, false)) {
    return undefined;
  }

  return new SceneVariableSet({ variables: [new ScopesVariable({ enable: true })] });
}

/**
 * What `scene.Component` resolves to: the document only. Surfaces compose whatever else they want
 * around it — see NotebookSceneControls.
 */
function NotebookSceneRenderer({ model }: SceneComponentProps<NotebookScene>) {
  const styles = useStyles2(getStyles);
  const { body, overlay, isComposing, uid } = model.useState();
  // Only where the route draws the notebook: the canvas can draw the same scene at the same time.
  const embedded = useIsNotebookEmbedded();
  const composerSession = isComposing && !embedded ? model.getComposerSession() : undefined;

  // The cells' comment buttons (see NotebookCellComments) all belong to this notebook. One that has not
  // been saved has no uid to comment on yet; the provider stays mounted regardless, so the first save does
  // not remount the document.
  return (
    <CommentsProvider target={{ kind: NOTEBOOK_KIND, name: uid ?? '' }}>
      <div className={cx(styles.container, composerSession && styles.composing)}>
        <NotebookHiddenVariables model={model} />
        <NotebookComposerSelectionContext.Provider value={composerSession}>
          <body.Component model={body} />
        </NotebookComposerSelectionContext.Provider>
        {overlay && <overlay.Component model={overlay} />}
        {/* The controls row is the page's, outside this container and sticky above it. */}
        {composerSession && <ComposerOverlay session={composerSession} belowStickyControls />}
      </div>
    </CommentsProvider>
  );
}

/**
 * ScopesVariable is UNSAFE_renderAsHidden and reaches ScopesContext only through its own renderer,
 * so mounting it is mandatory, not cosmetic: it starts with `loading: true` and resolves
 * validateAndUpdate only once setContext sees the context. Left unmounted, every query runner
 * depending on it (SceneQueryRunner sets dependsOnScopes) waits forever and no panel loads.
 * Same reason SoloPanelPage renders its hidden variables.
 */
function NotebookHiddenVariables({ model }: SceneComponentProps<NotebookScene>) {
  const { $variables } = model.useState();

  if (!$variables) {
    return null;
  }

  return (
    <>
      {$variables.state.variables
        .filter((variable) => variable.UNSAFE_renderAsHidden)
        .map((variable) => (
          <variable.Component model={variable} key={variable.state.key} />
        ))}
    </>
  );
}

const getStyles = () => ({
  container: css({
    display: 'flex',
    flexDirection: 'column',
    flexGrow: 1,
    // Chrome puts the caret in the editor on the same row when a press lands on selectable blank space beside it,
    // which focuses the cell. The space around the document is such space; everything inside it stays selectable.
    userSelect: 'none',
    '& > *': { userSelect: 'text' },
    // For Ctrl+P only: the PDF export never triggers print media and brings its own layout (see
    // NotebookPdfLayout). Shared width so the two agree on how wide a sheet is.
    '@media print': {
      maxWidth: `${PDF_PAGE_WIDTH_MM}mm`,
      margin: '0 auto',
    },
  }),
  // The Composer overlay covers this container exactly.
  composing: css({
    position: 'relative',
    // A stacking context, as the dashboard's container has: the Composer overlay's z-index then ranks it
    // within the notebook only, so the extension sidebar and app chrome stay above its pins and outlines.
    isolation: 'isolate',
  }),
});
