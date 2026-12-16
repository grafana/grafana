import { debounce, isEqual } from 'lodash';
import { type Unsubscribable } from 'rxjs';

import { t } from '@grafana/i18n';
import {
  SceneObjectStateChangedEvent,
  type SceneObjectState,
  type SceneObjectStateChangedPayload,
  type SceneTimeRangeLike,
  type VizPanel,
} from '@grafana/scenes';
import { appEvents } from 'app/core/app_events';
import { createErrorNotification } from 'app/core/copy/appNotification';
import { notifyApp } from 'app/core/reducers/appNotification';
import { StateManagerBase } from 'app/core/services/StateManagerBase';
import { buildSceneTimeRange } from 'app/features/dashboard-scene/serialization/shared/timeSettings';
import { vizPanelToSchemaV2 } from 'app/features/dashboard-scene/serialization/transformSceneToSaveModelSchemaV2';
import { dispatch } from 'app/store/store';
import { ShowConfirmModalEvent } from 'app/types/events';

import { NotebookAnalytics } from '../analytics/main';
import {
  NOTEBOOK_AUTOSAVE_CONFLICT_RESOLUTION,
  NOTEBOOK_AUTOSAVE_FAILED_REASON,
  NOTEBOOK_ENTRY_POINT,
  type NotebookEntryPoint,
} from '../analytics/types';
import {
  createNotebook,
  NotebookConflictError,
  readNotebookResourceVersion,
  type StoredCell,
  updateNotebook,
} from '../api/notebookResource';
import {
  buildNotebookTimeSettings,
  transformNotebookSceneToSaveModel,
} from '../serialization/transformNotebookSceneToSaveModel';
import { type NotebookElement, type PanelKind, type Spec as NotebookSpec } from '../types';

import { type NotebookScene } from './NotebookScene';
import { type NotebookCellItem } from './layout-notebook/NotebookCellItem';
import {
  buildCellSceneTimeRange,
  buildCellTimeRangeSpec,
  type CellTimeRangeSpec,
  withQueryOptionsTimeRange,
} from './layout-notebook/cellTimeRange';

const COMPOSER_REFRESH_SETTINGS = {
  refresh: 'autoRefresh',
  intervals: 'autoRefreshIntervals',
} as const;
const COMPOSER_PICKER_SETTINGS = { quickRanges: 'quickRanges' } as const;
const COMPOSER_RANGE_SETTINGS = {
  from: 'from',
  to: 'to',
  timeZone: 'timezone',
  weekStart: 'weekStart',
  fiscalYearStartMonth: 'fiscalYearStartMonth',
  UNSAFE_nowDelay: 'nowDelay',
} as const;

type ComposerCellTimeSettings = {
  panel: VizPanel;
  timeFrom?: string;
  timeTo?: string;
};

type PanelVizConfigState = Pick<VizPanel['state'], 'pluginId' | 'pluginVersion' | 'options' | 'fieldConfig'>;

/**
 * Two seconds is about how long a pause means someone stopped typing, rather than thinking mid-sentence.
 * Save sooner and we save in the middle of a word, and every save sends the whole notebook.
 */
const IDLE_BEFORE_SAVE_MS = 2000;

/** Every update writes a `resource_history` row, so this caps someone typing non-stop at 4 saves a minute. */
const MAX_WAIT_MS = 15000;

export type NotebookSaveStatus = 'idle' | 'pending' | 'saving' | 'saved' | 'error';

/** How a held-back save ended: see `NotebookAutosave.resume`. 'unchanged' when nothing needed writing. */
export interface NotebookSaveOutcome {
  status: 'saved' | 'save_failed' | 'conflict' | 'unchanged';
  message?: string;
}

export interface NotebookAutosaveState {
  status: NotebookSaveStatus;
  errorMessage?: string;
  isConflict?: boolean;
  // TODO: belongs on NotebookSceneState instead, flat, the way Dashboard keeps `version` on
  // DashboardSceneState — external readers (NotebookPageStateManager, the mutation-api commands)
  // already reach into this sibling object's state to get at it.
  /** The resource generation the last successful save produced, when the server reported one. */
  savedGeneration?: number;
  /** The resourceVersion the last successful save produced, when the server reported one. */
  savedResourceVersion?: string;
}

/**
 * Saves a notebook as it is changed, with no save button.
 *
 * It watches the scene's own state changes, not the edit history, because the edit history records a
 * typing session once at the first keystroke and would miss everything typed after it. It does not try to
 * work out which changes matter: `saveNow` compares what would be saved against what was saved last, and
 * skips the write when they match.
 *
 * Changes only count while the notebook is being edited. Reading one changes it too: the time picker is
 * there for readers, and using a panel writes to its options and field config. A cell's own time-range
 * toggle is there for readers too (see NotebookCellTimeRangeControl). All three belong to whoever was
 * reading rather than to the notebook, so all are held back from a save until someone editing says
 * otherwise. Writers that never enter edit mode call `saveDocumentChange` instead.
 */
export class NotebookAutosave extends StateManagerBase<NotebookAutosaveState> {
  /** The spec we treat as already written: what the last save sent, or the notebook as it was loaded. */
  private baseline?: string;
  /** The time settings of `baseline`, sent again for as long as nobody has edited them. */
  private savedTimeSettings?: NotebookSpec['timeSettings'];
  /** Edit mode reads the live settings. Composer keeps the settings from its last apply until save. */
  private pendingTimeSettings?: 'live' | NotebookSpec['timeSettings'];
  /** The viz config of each panel in `baseline`, by element name, sent again in place of the scene's. */
  private savedVizConfigs?: Map<string, PanelKind['spec']['vizConfig']>;
  /** The panel each saved viz config belongs to, so a reused element name cannot inherit it. */
  private savedVizPanels?: Map<string, VizPanel>;
  /** The panels whose viz config was edited this session, by element name. */
  private vizConfigsEdited = new Set<string>();
  /** Each cell's own time range in `baseline`, by cell identity. As `savedVizConfigs`. */
  private savedCellTimeRanges = new Map<NotebookCellItem, CellTimeRangeSpec | undefined>();
  /**
   * The panel in `baseline` and its own time override, by cell identity. As `savedCellTimeRanges`.
   *
   * The panel is held here rather than looked up in `savedVizPanels`, which is keyed by element name:
   * a layout may legally reference one element from more than one cell (see
   * NotebookLayoutManager.setElementBody), and that map keeps only the last of them.
   */
  private savedPanelTimeRanges = new Map<
    NotebookCellItem,
    { panel: VizPanel | undefined; timeRange: SceneTimeRangeLike | undefined }
  >();
  /** The cells whose own time range was edited this session, by cell identity. As `vizConfigsEdited`. */
  private cellTimeRangesEdited = new Set<NotebookCellItem>();
  // An Assistant apply replaces the scene before it is saved. Track authored settings for those
  // instances so later reader changes cannot become part of the pending write.
  private composerVizConfigs?: WeakMap<VizPanel, PanelKind['spec']['vizConfig']>;
  private composerCellTimeSettings?: WeakMap<NotebookCellItem, ComposerCellTimeSettings>;
  /** The panels a reader changed, by element name, waiting on the prompt edit mode opens with. */
  private vizConfigsChangedWhileReading = new Set<string>();
  /** Each panel's normalized state immediately before its first reader-owned change. */
  private vizConfigsBeforeReadingChange = new Map<
    string,
    { panel: VizPanel; config: PanelVizConfigState; wasEditedByWriter: boolean }
  >();
  /** Set while `discardVizChanges` writes, so restoring a panel is not recorded as editing it. */
  private restoringVizConfigs = false;
  /**
   * Whether the current difference from `baseline` came from an edit, not from a reader just looking at
   * the notebook. A reader using a panel changes scene state too. Without this flag, reopening the
   * notebook would save that change as if it were a real edit.
   */
  private editedByWriter = false;
  private changeSub?: Unsubscribable;
  private inFlight = false;
  /**
   * The time settings and cell ranges the save in flight carries, because `saveNow` clears the flags
   * that said so when the request starts. Without them a restore could not tell a writer's edit that
   * is mid-write from a reader's, and a blanket "not while saving" would skip the restore for the whole
   * visit — nothing runs it again when the request lands.
   */
  private inFlightTimeSettings?: NotebookSpec['timeSettings'];
  private inFlightCellTimeRangesEdited: ReadonlySet<NotebookCellItem> = new Set();
  /** Set while `write` adopts a freshly created uid, so that is not mistaken for someone's edit. */
  private adoptingUid = false;
  /** Set while ids the server gave cells are put on them, which changes no content and must not save. */
  private adoptingIds = false;
  /** Set by `overwriteConflict` for exactly the one write it forces through. Consumed in `write`. */
  private overwriteNextSave = false;
  private activeConflictPrompt?: symbol;
  /** The save now running, so a caller that reports an outcome can wait for the write to land. */
  private inFlightSave?: Promise<void>;
  private saveAgainWhenIdle = false;
  private changePending = false;
  private hasSavedOnce = false;
  /** Latched by `abandon`, for a notebook that is being deleted. Nothing writes again after it. */
  private abandoned = false;
  /**
   * Latched by `stop`, for a scene that has deactivated (navigated away from, tab closed). The
   * teardown flush still writes — the notebook's last edit deserves the attempt — but nothing here
   * may publish UI afterwards: the conflict prompt below is a global singleton modal, and one shown
   * after the user has already left would appear on whatever page they navigated to instead.
   */
  private stopped = false;
  /** Failures in a row since the last save that landed. `autosave_failed` sends this as `attempt`. */
  private failedAttempts = 0;
  /** Set between `suspend` and `resume`: changes are tracked, but nothing arms the debounce. */
  private suspended = false;
  /** Saves that landed, so `resume` can tell a write made while suspended (the page went hidden). */
  private savesLanded = 0;
  private savesLandedAtSuspend = 0;
  private entryPoint: NotebookEntryPoint = NOTEBOOK_ENTRY_POINT.NOTEBOOK_LIST;

  public constructor(private scene: NotebookScene) {
    super({ status: 'idle' });
  }

  public setEntryPoint(source: NotebookEntryPoint): void {
    this.entryPoint = source;
  }

  /** Begins watching for changes. Returns the teardown, which flushes anything still pending. */
  public start(): () => void {
    this.stopped = false;
    if (this.baseline === undefined) {
      // Entering edit mode publishes state changes of its own, so without a baseline the first
      // comparison would write the notebook straight back unchanged.
      this.recordWritten(this.buildSpecToSave());
    } else if (this.editedByWriter) {
      // A scene is cached and reactivated when you come back to a notebook, so this can be the same
      // controller holding an edit that never reached the server. Reschedule only if that edit came from
      // someone allowed to write. A reader using a panel leaves the same kind of difference behind, and
      // reopening the notebook must not save it.
      this.schedule();
    }

    this.changeSub = this.scene.subscribeToEvent(SceneObjectStateChangedEvent, ({ payload }) => {
      if (this.adoptingUid || this.adoptingIds || this.restoringVizConfigs) {
        return;
      }

      const revizzedPanel = changedVizConfigElement(payload, this.scene);

      if (!this.scene.state.isEditing) {
        // Remembered because it survives into edit mode looking like a change to the notebook.
        if (revizzedPanel) {
          this.vizConfigsChangedWhileReading.add(revizzedPanel);
          const panel = this.scene.state.body.state.cells.find(
            (cell) => cell.state.elementName === revizzedPanel && cell.state.body === payload.changedObject
          )?.state.body;
          const config = panelVizConfigState(payload.prevState);
          if (panel && config && !this.vizConfigsBeforeReadingChange.has(revizzedPanel)) {
            this.vizConfigsBeforeReadingChange.set(revizzedPanel, {
              panel,
              config,
              wasEditedByWriter: this.vizConfigsEdited.has(revizzedPanel),
            });
          }
        }
        return;
      }

      if (changesTimeSettings(payload, this.scene)) {
        if (this.scene.state.isComposing) {
          this.recordComposerTimeEdit(payload);
        } else {
          this.pendingTimeSettings = 'live';
        }
      }

      if (revizzedPanel) {
        this.markVizConfigEdited(revizzedPanel);
      }

      const changedCell = changedCellTimeRange(payload, this.scene);
      if (changedCell) {
        this.markCellTimeRangeEdited(changedCell);
      }

      // Entering edit mode and the trailing empty block it keeps ready (see NotebookLayoutManager)
      // both publish state changes of their own, with nothing yet different to write. Answered once
      // and handed to `schedule`, because working it out serializes every panel in the notebook.
      const somethingToWrite = this.hasSomethingToWrite();
      if (somethingToWrite) {
        this.editedByWriter = true;
      }

      this.schedule(somethingToWrite);
    });

    // Not beforeunload: adding an unload listener stops the browser reusing the page when you navigate
    // back, for everyone. Going hidden is the last thing a page is sure to see before it disappears.
    document.addEventListener('visibilitychange', this.onVisibilityChange);

    return () => this.stop();
  }

  /**
   * Saves a change made by a writer that does not go through edit mode, and waits for the write.
   *
   * The mutation API has no edit mode to enter (see `requiresNotebookEdit`), so its writes never set
   * `isEditing` and the change signal above ignores them. A write command that skips this does not save.
   *
   * It waits instead of leaving the save on the debounce because the caller reports an outcome: the
   * assistant tells someone their notebook was written, and only the finished request knows whether it
   * was. Throws when the save failed, so the caller can say that rather than claim a write that never
   * reached the server.
   *
   * `overwrite` is a writer's answer to a conflict it already reported: it skips the resourceVersion
   * precondition for this one write, as `overwriteConflict` does for the modal's answer.
   */
  public async saveDocumentChange({ overwrite = false }: { overwrite?: boolean } = {}): Promise<void> {
    // Added to, not assigned: the modal's own answer may already be waiting to be used.
    this.overwriteNextSave ||= overwrite;
    this.markDocumentChange();
    try {
      await this.awaitPendingSave();
    } finally {
      // A save that found nothing to write never consumes it, and it must not reach a later one.
      if (overwrite) {
        this.overwriteNextSave = false;
      }
    }
  }

  public markDocumentChange(): void {
    this.pendingTimeSettings = 'live';
    this.composerVizConfigs = undefined;
    this.composerCellTimeSettings = undefined;
    for (const name of this.savedVizConfigs?.keys() ?? []) {
      this.vizConfigsEdited.add(name);
    }
    for (const cell of this.scene.state.body.state.cells) {
      this.cellTimeRangesEdited.add(cell);
    }
    this.scheduleDocumentChange();
  }

  /** Capture the authored settings of the replacement before the reader can change them. */
  public markComposerDocumentChange(spec: NotebookSpec): void {
    this.pendingTimeSettings = structuredClone(spec.timeSettings);
    this.vizConfigsEdited.clear();
    this.cellTimeRangesEdited.clear();
    const vizConfigs = (this.composerVizConfigs ??= new WeakMap());
    const cellTimeSettings = (this.composerCellTimeSettings ??= new WeakMap());
    for (const cell of this.scene.state.body.contentCells()) {
      const panel = cell.state.body;
      const element = spec.elements[cell.state.elementName];
      if (panel && element?.kind === 'Panel') {
        const { timeFrom, timeTo } = element.spec.data.spec.queryOptions;
        vizConfigs.set(panel, structuredClone(element.spec.vizConfig));
        cellTimeSettings.set(cell, { panel, timeFrom, timeTo });
      }
    }
    this.scheduleDocumentChange();
  }

  private scheduleDocumentChange(): void {
    this.vizConfigsChangedWhileReading.clear();
    this.vizConfigsBeforeReadingChange.clear();
    if (!this.hasSomethingToWrite({ ignoreKeyOrder: true })) {
      this.discardNoopSave();
      return;
    }
    this.editedByWriter = true;
    this.schedule(true);
  }

  private recordComposerTimeEdit({ changedObject, partialUpdate }: SceneObjectStateChangedPayload): void {
    const { refreshPicker, timePicker } = this.scene.state;
    const keys =
      changedObject === refreshPicker
        ? COMPOSER_REFRESH_SETTINGS
        : changedObject === timePicker
          ? COMPOSER_PICKER_SETTINGS
          : COMPOSER_RANGE_SETTINGS;
    const edited = Object.entries(keys).filter(([sceneKey]) => sceneKey in partialUpdate);
    if (!edited.length) {
      return;
    }

    // A refresh edit must not adopt a time range the reader chose in Viewing.
    const live = buildNotebookTimeSettings(this.scene);
    const authored = { ...this.timeSettingsForSave(this.pendingTimeSettings ?? this.inFlightTimeSettings, live) };
    for (const [, specKey] of edited) {
      Object.assign(authored, { [specKey]: live[specKey] });
    }
    this.pendingTimeSettings = authored;
  }

  /** Composer edits the settings the notebook would save, even if the reader's view differs. */
  public readSpecForComposer(): NotebookSpec {
    return structuredClone(this.buildSpecToSave(this.pendingTimeSettings ?? this.inFlightTimeSettings));
  }

  /**
   * Holds every save back until `resume`, for a Composer session: its edits stay unsaved, as a dashboard's
   * do, and are written once when it ends. Whatever is already waiting is written first, so the session
   * starts from a saved notebook.
   *
   * Changes are still tracked and reported as pending. A page going hidden still writes them: that is the
   * last thing a closing tab is sure to see, and holding back then would drop them without a word.
   */
  public suspend(): void {
    this.flush();
    this.suspended = true;
    this.savesLandedAtSuspend = this.savesLanded;
  }

  /** Ends `suspend` and writes what it held back, through the usual save and conflict path. */
  public async resume(): Promise<NotebookSaveOutcome> {
    this.suspended = false;
    if (this.state.status === 'error' && !this.state.isConflict) {
      this.retry();
    }
    const outcome = await this.settlePendingSave();
    return outcome.status === 'unchanged' && this.savesLanded > this.savesLandedAtSuspend
      ? { status: 'saved' }
      : outcome;
  }

  /**
   * Tries a failed save again and resolves with how it ended. A conflict is left to the conflict prompt,
   * which is where overwriting is decided: resending the same revision would only conflict again.
   */
  public retrySave(): Promise<NotebookSaveOutcome> {
    // A retry from a previous session must leave the current session's changes pending until exit.
    if (this.suspended) {
      return Promise.resolve({ status: 'unchanged' });
    }
    if (this.state.status === 'error' && this.state.isConflict) {
      return Promise.resolve(this.failureOutcome());
    }
    this.retry();
    return this.settlePendingSave();
  }

  /** Writes whatever is waiting now, and resolves with how that went. */
  private async settlePendingSave(): Promise<NotebookSaveOutcome> {
    if (!this.changePending && !this.inFlightSave && this.state.status !== 'error') {
      return { status: 'unchanged' };
    }
    const savesBefore = this.savesLanded;
    if (this.changePending) {
      // Armed so the flush below has a save to run: a suspended schedule never armed one.
      this.scheduleSave();
    }
    try {
      await this.awaitPendingSave();
      return { status: this.savesLanded > savesBefore ? 'saved' : 'unchanged' };
    } catch {
      return this.failureOutcome();
    }
  }

  private failureOutcome(): NotebookSaveOutcome {
    return {
      status: this.state.isConflict ? 'conflict' : 'save_failed',
      message: this.state.errorMessage,
    };
  }

  /**
   * Records the time settings the notebook was loaded with, instead of letting `start()` read them off
   * the scene — by then url sync has applied any `?from=&to=`, so the baseline would adopt a reader's
   * deep link as the notebook's own range and put it back for everyone.
   */
  public recordLoadedTimeSettings(timeSettings: NotebookSpec['timeSettings']): void {
    // Before the first baseline only, which also keeps the two in step: `buildSpecToSave` substitutes
    // this, so `recordWritten` serializes the values it is recording.
    if (this.baseline !== undefined) {
      return;
    }

    // Never the stored `hideTimepicker`: the scene ignores it, and `buildSpecToSave` substitutes this
    // whenever time was not edited, so keeping it would write `true` back on every cell or title save.
    this.savedTimeSettings = { ...timeSettings, hideTimepicker: false };
  }

  /**
   * Marks the start of an editing session.
   *
   * A time range or a panel's look left behind by reading the notebook belongs to whoever was reading
   * it, so a session starts by disowning what is there and counts only the changes made from here on.
   */
  public notifyEditingStarted(): void {
    // An applied Composer change can still be waiting to save, for example after a failed request.
    if (this.pendingTimeSettings === 'live') {
      this.pendingTimeSettings = undefined;
    }
    this.vizConfigsEdited.clear();
    this.cellTimeRangesEdited.clear();
  }

  private clearPendingEditOwnership(): void {
    this.pendingTimeSettings = undefined;
    this.vizConfigsEdited.clear();
    this.cellTimeRangesEdited.clear();
    this.editedByWriter = false;
  }

  public markVisualizationEdited(elementName: string, wasEditing = this.scene.state.isEditing): void {
    if (!wasEditing || this.scene.state.isDraft) {
      return;
    }
    this.markVizConfigEdited(elementName);
    const somethingToWrite = this.hasSomethingToWrite();
    if (somethingToWrite) {
      this.editedByWriter = true;
    }
    this.schedule(somethingToWrite);
    if (this.stopped) {
      this.flush();
    }
  }

  private markVizConfigEdited(elementName: string): void {
    this.vizConfigsEdited.add(elementName);
    if (!this.scene.state.isComposing && !this.composerVizConfigs) {
      return;
    }

    const panel = collectVizPanels(this.scene).get(elementName);
    if (!panel) {
      return;
    }
    if (this.scene.state.isComposing) {
      const element = vizPanelToSchemaV2(panel);
      if (element.kind === 'Panel') {
        (this.composerVizConfigs ??= new WeakMap()).set(panel, structuredClone(element.spec.vizConfig));
      }
    } else {
      this.composerVizConfigs?.delete(panel);
    }
  }

  private markCellTimeRangeEdited(cell: NotebookCellItem): void {
    this.cellTimeRangesEdited.add(cell);
    const panel = cell.state.body;
    if (!this.scene.state.isComposing || !panel) {
      this.composerCellTimeSettings?.delete(cell);
      return;
    }

    const range = cell.state.$timeRange;
    const element = vizPanelToSchemaV2(panel);
    if (element.kind === 'Panel') {
      const { timeFrom, timeTo } = element.spec.data.spec.queryOptions;
      (this.composerCellTimeSettings ??= new WeakMap()).set(cell, {
        panel,
        timeFrom: range?.state.from ?? timeFrom,
        timeTo: range?.state.to ?? timeTo,
      });
    }
  }

  /**
   * The panels a reader changed and nobody has decided about yet. Empty means nothing to ask about.
   *
   * Counts only panels with a saved look to go back to, because offering to discard one without it
   * would answer the prompt by doing nothing.
   */
  public viewOnlyVizChanges(): string[] {
    const restorable = new Map<string, PanelKind['spec']['vizConfig']>();
    for (const { elementName, vizConfig } of this.restorablePanels()) {
      restorable.set(elementName, vizConfig);
    }

    const currentPanels = collectVizPanels(this.scene);
    const changes: string[] = [];
    for (const name of this.vizConfigsChangedWhileReading) {
      const savedVizConfig = restorable.get(name);
      const beforeChange = this.vizConfigsBeforeReadingChange.get(name);
      const currentPanel = currentPanels.get(name);
      const currentConfig = currentPanel && panelVizConfigState(currentPanel.state);
      if (beforeChange && this.vizConfigsEdited.has(name)) {
        beforeChange.wasEditedByWriter = true;
      }
      if (
        !savedVizConfig ||
        !beforeChange ||
        currentPanel !== beforeChange.panel ||
        !currentConfig ||
        isEqual(beforeChange.config, currentConfig)
      ) {
        this.vizConfigsChangedWhileReading.delete(name);
        this.vizConfigsBeforeReadingChange.delete(name);
      } else {
        changes.push(name);
      }
    }

    return changes;
  }

  /**
   * Resolves the panels `viewOnlyVizChanges` reported, for a caller that is about to apply a spec of its
   * own and so has no modal to show (APPLY_NOTEBOOK_SPEC, from the assistant). The vizConfig for each
   * element is read off the scene/autosave directly rather than off the caller's spec, so the result is
   * correct regardless of what that spec happens to say about the same panel: 'keep' is the panel's
   * current live look, 'discard' is its look from immediately before the reader changed it. That is
   * usually the saved look, but can include an edit whose save failed, as in `discardVizChanges`.
   * Reads only: the scene is replaced by the caller's write, so nothing here needs restoring.
   */
  public resolveViewOnlyVizChanges(action: 'keep' | 'discard'): Map<string, PanelKind['spec']['vizConfig']> {
    const pending = new Set(this.viewOnlyVizChanges());
    const resolved = new Map<string, PanelKind['spec']['vizConfig']>();

    if (action === 'discard') {
      for (const { elementName, panel } of this.restorablePanels()) {
        const beforeChange = this.vizConfigsBeforeReadingChange.get(elementName);
        if (!pending.has(elementName) || !beforeChange || beforeChange.panel !== panel) {
          continue;
        }

        // Serialized like a save would, from a copy of the panel carrying the earlier look, so the live
        // panel keeps showing the reader's change until the write replaces it.
        const element = vizPanelToSchemaV2(panel.clone(beforeChange.config));
        if (element.kind === 'Panel') {
          resolved.set(elementName, element.spec.vizConfig);
        }
      }
      return resolved;
    }

    const liveVizConfigs = collectVizConfigs(transformNotebookSceneToSaveModel(this.scene));
    for (const name of pending) {
      const vizConfig = liveVizConfigs.get(name);
      if (vizConfig) {
        resolved.set(name, vizConfig);
      }
    }
    return resolved;
  }

  /** Treats the named panels' current look as the notebook's own, so the next save writes it. */
  public keepVizChanges(elementNames: string[]): void {
    for (const name of elementNames) {
      this.markVizConfigEdited(name);
    }

    this.vizConfigsChangedWhileReading.clear();
    this.vizConfigsBeforeReadingChange.clear();
    // Set like any other edit, so a save that fails here is retried when the notebook is reopened.
    this.editedByWriter = true;
    this.schedule();
  }

  /**
   * Puts back the look from immediately before reading changed it. This is usually the saved look, but
   * can include an edit whose save failed. Goes through the panel's own setters rather than `setState`
   * because those also drop its cached processed data, which the old look would otherwise keep drawing.
   */
  public discardVizChanges(): void {
    let restoredWriterEdit = false;
    this.restoringVizConfigs = true;
    try {
      for (const { elementName, panel } of this.restorablePanels()) {
        const beforeChange = this.vizConfigsBeforeReadingChange.get(elementName);
        if (!this.vizConfigsChangedWhileReading.has(elementName) || !beforeChange || beforeChange.panel !== panel) {
          continue;
        }

        panel.onOptionsChange(beforeChange.config.options, true);
        panel.onFieldConfigChange(beforeChange.config.fieldConfig, true);
        if (beforeChange.wasEditedByWriter) {
          restoredWriterEdit = true;
          this.vizConfigsEdited.add(elementName);
        }
      }
    } finally {
      this.restoringVizConfigs = false;
    }

    this.vizConfigsChangedWhileReading.clear();
    this.vizConfigsBeforeReadingChange.clear();

    if (restoredWriterEdit) {
      this.editedByWriter = true;
      this.schedule();
    }
  }

  /**
   * Puts back the time settings and cell ranges a reader moved, so the notebook opens on its own range.
   *
   * Saves already hold these back (`buildSpecToSave`); this is the other half, because the page caches
   * the scene and hands the same one back on the next visit.
   */
  public discardViewOnlyTimeChanges(): void {
    // Replacing `$timeRange` on a live tree would orphan every cell range's ancestor subscription
    // (SceneTimeRangeTransformerBase resolves it once, at activation) and make url sync rewrite the
    // address bar. So a notebook still open in an embed keeps the reader's range.
    if (this.scene.isActive) {
      return;
    }

    const saved = this.savedTimeSettings;
    // Set alongside the cell baselines in `recordWritten`, so its absence covers those too.
    if (!saved) {
      return;
    }

    // Gated apart from the cell ranges below: an unsaved notebook range is the writer's own (debounced,
    // in flight, or back on the flag after a failed save) and says nothing about what a reader did to a
    // cell.
    if (!this.pendingTimeSettings && !this.inFlightTimeSettings) {
      // Rebuilt, not patched, so `value` is re-evaluated with the rest.
      this.scene.setState({ $timeRange: buildSceneTimeRange(saved) });

      const { refreshPicker } = this.scene.state;
      if (refreshPicker.state.refresh !== saved.autoRefresh) {
        refreshPicker.setState({ refresh: saved.autoRefresh });
      }
    }

    this.restoreSavedCellTimeRanges();
  }

  private restoreSavedCellTimeRanges(): void {
    const currentCells = new Set(this.scene.state.body.state.cells);

    for (const [cell, savedRange] of this.savedCellTimeRanges) {
      // A cell that has left the notebook, or whose panel was replaced, is not the one this entry was
      // recorded for.
      const panel = cell.state.body;
      const savedPanel = this.savedPanelTimeRanges.get(cell);
      if (
        !savedPanel ||
        this.cellTimeRangesEdited.has(cell) ||
        this.inFlightCellTimeRangesEdited.has(cell) ||
        !currentCells.has(cell) ||
        panel !== savedPanel.panel
      ) {
        continue;
      }

      const savedPanelRange = savedPanel.timeRange;
      const currentRange = cell.state.$timeRange ? buildCellTimeRangeSpec(cell.state.$timeRange) : undefined;
      if (isEqual(currentRange, savedRange) && panel?.state.$timeRange === savedPanelRange) {
        continue;
      }

      cell.setState({ $timeRange: savedRange ? buildCellSceneTimeRange(savedRange.from, savedRange.to) : undefined });
      // Setting a cell range clears the panel's own override (see setCellTimeRange), so it has to go
      // back too or a reader's toggle costs the notebook a `timeFrom` of its own. Not via
      // setCellTimeRange: that runs the cell's queries, which SceneQueryRunner does even off screen.
      panel?.setState({ $timeRange: savedPanelRange });
    }
  }

  /**
   * The panels with an authored look to go back to. Skips one whose plugin has not loaded, because
   * restoring re-applies that plugin's defaults and an unrendered panel has nothing to restore.
   */
  private *restorablePanels() {
    const saved = this.savedVizConfigs;
    const savedPanels = this.savedVizPanels;
    for (const cell of this.scene.state.body.state.cells) {
      const { elementName, body: panel } = cell.state;
      if (!panel?.getPlugin()) {
        continue;
      }

      const vizConfig =
        this.composerVizConfigs?.get(panel) ??
        (panel === savedPanels?.get(elementName) ? saved?.get(elementName) : undefined);
      if (vizConfig) {
        yield { elementName, panel, vizConfig };
      }
    }
  }

  public hasInFlightSave(): boolean {
    return this.inFlight;
  }

  /**
   * Waits for the save already running, if there is one. Unlike `awaitPendingSave` it never brings a
   * waiting edit forward, and it does not throw when a save failed.
   *
   * For a caller that needs `savedResourceVersion` to be settled and has no business saving someone's
   * edit: starting that save here could conflict and raise the overwrite modal over a request that is
   * about to put the same question to the person somewhere else.
   */
  public async awaitInFlightSave(): Promise<void> {
    while (this.inFlightSave) {
      await this.inFlightSave;
    }
  }

  /**
   * Whether someone else saved the notebook after this scene loaded it, for a write from outside the
   * notebook that should be refused rather than overwrite theirs.
   */
  public async isSavedElsewhere(): Promise<boolean> {
    const uid = this.scene.state.uid;
    if (!uid || this.state.savedResourceVersion === undefined) {
      return false;
    }

    // Let a save of this scene's own that is already running land first. Otherwise the server can
    // already hold a version this scene wrote but has not yet recorded, which would read as someone
    // else's save. Only one already running: bringing a waiting edit forward could conflict and raise
    // the overwrite modal for it while the caller is about to ask the person elsewhere.
    await this.awaitInFlightSave();
    const serverVersion = await readNotebookResourceVersion(uid);
    // Read after the request, not before: a save that finished during it moved both versions.
    const savedVersion = this.state.savedResourceVersion;
    return serverVersion !== undefined && savedVersion !== undefined && serverVersion !== savedVersion;
  }

  /**
   * Brings forward the save the debounce was already going to make, for a caller about to read the
   * notebook back from the server. Unlike `saveDocumentChange` it claims nothing on the way.
   *
   * Throws when the save failed, including one that failed earlier and was never retried — either
   * way the server's copy is behind.
   */
  public async awaitPendingSave(): Promise<void> {
    this.flush();

    // A save already running leaves this one queued behind it, and the queued one carries the
    // change, so awaiting a single request would return too early.
    while (this.inFlightSave) {
      await this.inFlightSave;
    }

    if (this.state.status === 'error') {
      throw new Error(this.state.errorMessage ?? 'The notebook could not be saved.');
    }
  }

  /** Tries a failed save again. A failure waits for the next change, which may never come. */
  public retry(): void {
    this.schedule();
    this.flush();
  }

  /**
   * The Retry button's own entry, so the press is counted and an overwrite, which also calls `retry`,
   * is not: that one is already reported as the answer to the conflict prompt.
   */
  public retryFromButton(): void {
    NotebookAnalytics.autosaveRetried(this.scene.state.uid ?? '', this.failedAttempts);
    this.retry();
  }

  /**
   * Forces a conflicting save through, as the user chose after being told someone else saved first.
   *
   * Skips the resourceVersion precondition for this one write rather than resend the same stale value,
   * which would only produce the identical conflict again. There is nothing to merge: this notebook's
   * current content, whatever it now is, simply wins.
   */
  public overwriteConflict(): boolean {
    // Scheduling another edit clears the status bit. The active prompt still owns the conflict.
    if ((!this.state.isConflict && this.activeConflictPrompt === undefined) || this.stopped || this.abandoned) {
      return false;
    }
    this.activeConflictPrompt = undefined;
    this.overwriteNextSave = true;
    this.retry();
    return true;
  }

  /** Writes a pending save immediately, if there is one. */
  public flush(): void {
    this.scheduleSave.flush();
  }

  /**
   * Gives up on saving, for a notebook that is about to stop existing.
   *
   * Delete is the only caller. Without this, both the pending debounce and the teardown flush that
   * `start` returns would write the spec back to a resource the server has already removed, turning a
   * successful delete into a failed save. Cancelling the debounce alone would very nearly do, but the
   * change subscription can still fire while the scene tears down, so the flag is what makes it certain.
   *
   * A save already in flight is left to land; the delete simply follows it.
   */
  public abandon(): void {
    this.abandoned = true;
    this.scheduleSave.cancel();
    this.setState({ status: 'idle', errorMessage: undefined, isConflict: false });
  }

  private stop(): void {
    // Leaving never drops what a suspension held back. Composer resumes before the scene stops, so this
    // only covers a teardown that skipped it.
    if (this.suspended) {
      this.suspended = false;
      if (this.changePending) {
        this.scheduleSave();
      }
    }
    // Set before `flush`, not after: `flush` can itself resolve asynchronously (see `saveNow`), and
    // `stopped` has to already be true by the time that resolution runs.
    this.stopped = true;
    this.activeConflictPrompt = undefined;
    document.removeEventListener('visibilitychange', this.onVisibilityChange);
    this.changeSub?.unsubscribe();
    this.changeSub = undefined;
    this.flush();
  }

  private onVisibilityChange = (): void => {
    if (document.visibilityState === 'hidden') {
      // Writes what a suspension holds back too: see `suspend`.
      if (this.suspended && this.changePending) {
        this.scheduleSave();
      }
      this.flush();
    }
  };

  private scheduleSave = debounce(() => this.saveNow(), IDLE_BEFORE_SAVE_MS, { maxWait: MAX_WAIT_MS });

  private schedule(somethingToWrite = this.hasSomethingToWrite()): void {
    if (this.abandoned || !somethingToWrite) {
      return;
    }

    this.changePending = true;

    // Guarded so a keystroke does not publish state on every character.
    if (this.state.status !== 'pending') {
      this.setState({ status: 'pending', isConflict: false });
    }

    if (this.suspended) {
      return;
    }
    this.scheduleSave();
  }

  /**
   * Most state changes leave the saved notebook exactly as it is: opening a modal, a query finishing, a
   * reader moving their own time range. Scheduling those would have the notebook report unsaved changes
   * it does not have.
   */
  private hasSomethingToWrite({ ignoreKeyOrder = false }: { ignoreKeyOrder?: boolean } = {}): boolean {
    // Already known to differ, so a keystroke does not pay for a comparison.
    if (this.state.status === 'pending') {
      return true;
    }

    // A save in flight leaves the baseline on the older spec, so an edit back to what the server is
    // about to hold would look like nothing to write when it is the next thing to write.
    if (this.inFlight) {
      return true;
    }

    // Serializing walks the whole scene, and a scene that cannot be serialized is a bug somewhere else.
    // Throwing here would report it in whatever changed the scene, which has nowhere to say so, and the
    // notebook would look fine while nothing saved. Assume there is work and let the save report it.
    try {
      return !this.matchesBaseline(JSON.stringify(this.buildSpecToSave()), ignoreKeyOrder);
    } catch {
      return true;
    }
  }

  private matchesBaseline(serialized: string, ignoreKeyOrder: boolean): boolean {
    // Whole-document applies can serialize the same content with a different object key order.
    return (
      serialized === this.baseline ||
      (ignoreKeyOrder && this.baseline !== undefined && isEqual(JSON.parse(serialized), JSON.parse(this.baseline)))
    );
  }

  /**
   * The notebook as the server holds it once pending changes are written, for a caller that reads the
   * saved notebook alongside it. A reader's time range or panel look is left out, as a save leaves it out.
   */
  public getSpecAsSaved(): NotebookSpec {
    return this.buildSpecToSave();
  }

  /**
   * The spec a save would send: the scene as it is, except for the parts a reader owns rather than the
   * notebook, which stay as they were saved. Time settings are one, panel viz configs are the other.
   */
  private buildSpecToSave(
    pendingTimeSettings = this.pendingTimeSettings,
    vizConfigsEdited = this.vizConfigsEdited,
    cellTimeRangesEdited = this.cellTimeRangesEdited
  ): NotebookSpec {
    const spec = transformNotebookSceneToSaveModel(this.scene);
    return {
      ...spec,
      timeSettings: this.timeSettingsForSave(pendingTimeSettings, spec.timeSettings),
      elements: this.withComposerPanelSettings(
        this.withSavedCellTimeRanges(this.withSavedVizConfigs(spec.elements, vizConfigsEdited), cellTimeRangesEdited)
      ),
    };
  }

  private withComposerPanelSettings(elements: NotebookSpec['elements']): NotebookSpec['elements'] {
    if (!this.composerVizConfigs && !this.composerCellTimeSettings) {
      return elements;
    }

    for (const cell of this.scene.state.body.contentCells()) {
      const { body: panel, elementName } = cell.state;
      const element = elements[elementName];
      if (!panel || element?.kind !== 'Panel') {
        continue;
      }

      const vizConfig = this.composerVizConfigs?.get(panel);
      let updated = vizConfig ? { ...element, spec: { ...element.spec, vizConfig } } : element;

      const timeSettings = this.composerCellTimeSettings?.get(cell);
      const { timeFrom, timeTo } = element.spec.data.spec.queryOptions;
      if (timeSettings?.panel === panel && (timeFrom !== timeSettings.timeFrom || timeTo !== timeSettings.timeTo)) {
        updated = withQueryOptionsTimeRange(updated, { from: timeSettings.timeFrom, to: timeSettings.timeTo });
      }
      elements[elementName] = updated;
    }
    return elements;
  }

  private timeSettingsForSave(
    pending: typeof this.pendingTimeSettings,
    live: NotebookSpec['timeSettings']
  ): NotebookSpec['timeSettings'] {
    return pending === 'live' ? live : (pending ?? this.savedTimeSettings ?? live);
  }

  private withSavedCellTimeRanges(
    elements: NotebookSpec['elements'],
    cellTimeRangesEdited: ReadonlySet<NotebookCellItem>
  ): NotebookSpec['elements'] {
    const saved = this.savedCellTimeRanges;
    if (!saved.size) {
      return elements;
    }

    // APPLY_NOTEBOOK_SPEC (a whole-document rewrite) replaces every cell with a new instance
    // that commonly reuses the old elementName, so a saved entry from before that replace can
    // no longer be trusted just because cellTimeRangesEdited doesn't (yet) know the new instance.
    const currentCells = new Set(this.scene.state.body.state.cells);
    const result: Record<string, NotebookElement> = { ...elements };
    for (const [cell, savedTimeRange] of saved) {
      if (cellTimeRangesEdited.has(cell) || !currentCells.has(cell)) {
        continue;
      }
      const element = result[cell.state.elementName];
      if (element?.kind !== 'Panel') {
        continue;
      }

      if (savedTimeRange) {
        // Reinstate the saved cell range, overriding whatever a reader's own toggle left live.
        result[cell.state.elementName] = withQueryOptionsTimeRange(element, savedTimeRange);
        continue;
      }

      const { timeFrom, timeTo } = element.spec.data.spec.queryOptions;
      if (timeFrom && timeTo) {
        result[cell.state.elementName] = withQueryOptionsTimeRange(element, undefined);
      }
    }

    return result;
  }

  /**
   * Puts the saved viz config back on the panels nobody edited this session. One that was edited keeps
   * the scene's, and one added this session has nothing saved yet, so its own stands until it is.
   */
  private withSavedVizConfigs(
    elements: NotebookSpec['elements'],
    vizConfigsEdited: ReadonlySet<string>
  ): NotebookSpec['elements'] {
    const saved = this.savedVizConfigs;
    const savedPanels = this.savedVizPanels;
    if (!saved?.size || !savedPanels?.size) {
      return elements;
    }

    const currentPanels = collectVizPanels(this.scene);
    const result: Record<string, NotebookElement> = {};
    for (const [name, element] of Object.entries(elements)) {
      const savedVizConfig =
        !vizConfigsEdited.has(name) && currentPanels.get(name) === savedPanels.get(name) ? saved.get(name) : undefined;
      result[name] =
        element.kind === 'Panel' && savedVizConfig
          ? { ...element, spec: { ...element.spec, vizConfig: savedVizConfig } }
          : element;
    }

    return result;
  }

  /** Records a spec as one there is no longer any reason to write. */
  private recordWritten(
    spec: NotebookSpec,
    serialized = JSON.stringify(spec),
    panels = collectVizPanels(this.scene),
    cells = this.scene.state.body.contentCells(),
    cellTimeRangesEdited: ReadonlySet<NotebookCellItem> = this.cellTimeRangesEdited
  ): void {
    this.baseline = serialized;
    this.savedTimeSettings = spec.timeSettings;
    this.savedVizConfigs = collectVizConfigs(spec);
    this.savedVizPanels = panels;
    this.savedCellTimeRanges = collectCellTimeRangesFromSpec(spec, cells);
    this.savedPanelTimeRanges = this.collectPanelTimeRanges(cells, cellTimeRangesEdited);
  }

  /**
   * The panel's own time override for each cell, as the spec just written leaves it.
   *
   * From the scene, not the spec: a one-sided override (`timeFrom` with no `timeTo`) stays on the panel
   * and never becomes a cell range, so `collectCellTimeRangesFromSpec` records nothing for it.
   *
   * Only a cell whose range this save wrote is read from the scene. Any other can be showing a reader's
   * toggle, which clears the panel's override, so reading it now would record that loss as saved.
   */
  private collectPanelTimeRanges(
    cells: NotebookCellItem[],
    cellTimeRangesEdited: ReadonlySet<NotebookCellItem>
  ): typeof this.savedPanelTimeRanges {
    const previous = this.savedPanelTimeRanges;
    const ranges: typeof this.savedPanelTimeRanges = new Map();

    for (const cell of cells) {
      const panel = cell.state.body;
      const carried = !cellTimeRangesEdited.has(cell) ? previous.get(cell) : undefined;
      // The panel keeps tracking the scene; only the override is carried. A cell converted since
      // (`setElementBody`) is not in `cellTimeRangesEdited`, so a frozen entry would name the old panel
      // and the restore would skip that cell for good.
      const keepSaved = carried !== undefined && carried.panel === panel;
      ranges.set(cell, { panel, timeRange: keepSaved ? carried.timeRange : panel?.state.$timeRange });
    }

    return ranges;
  }

  /** What to report when there is nothing waiting to be written. */
  private restingStatus(): NotebookSaveStatus {
    return this.hasSavedOnce ? 'saved' : 'idle';
  }

  private discardNoopSave(): void {
    this.scheduleSave.cancel();
    this.changePending = false;
    this.activeConflictPrompt = undefined;
    this.overwriteNextSave = false;
    this.clearPendingEditOwnership();
    this.failedAttempts = 0;
    const status = this.restingStatus();
    if (this.state.status !== status || this.state.errorMessage !== undefined || this.state.isConflict) {
      this.setState({ status, errorMessage: undefined, isConflict: false });
    }
  }

  private saveNow(): void {
    if (this.abandoned) {
      return;
    }

    // Two writes in flight can land out of order and let the older spec win.
    if (this.inFlight) {
      this.saveAgainWhenIdle = true;
      return;
    }

    this.changePending = false;

    const pendingTimeSettings = this.pendingTimeSettings;
    const vizConfigsEdited = new Set(this.vizConfigsEdited);
    const cellTimeRangesEdited = new Set(this.cellTimeRangesEdited);
    const editedByWriter = this.editedByWriter;
    const panels = collectVizPanels(this.scene);
    const cells = this.scene.state.body.contentCells();

    let spec: NotebookSpec;
    let serialized: string;
    try {
      spec = this.buildSpecToSave(pendingTimeSettings, vizConfigsEdited, cellTimeRangesEdited);
      serialized = JSON.stringify(spec);
    } catch (error) {
      // `hasSomethingToWrite` leaves this for the save to report, because this is the one place with
      // somewhere to say it. A notebook whose spec cannot be built is not going to save.
      this.failedAttempts += 1;
      NotebookAnalytics.autosaveFailed(
        this.scene.state.uid ?? '',
        NOTEBOOK_AUTOSAVE_FAILED_REASON.BUILD_FAILED,
        this.failedAttempts
      );
      const message = error instanceof Error ? error.message : String(error);
      this.setState({ status: 'error', errorMessage: message, isConflict: false });
      this.notifySaveFailed(message);
      return;
    }

    if (this.matchesBaseline(serialized, pendingTimeSettings !== undefined)) {
      // Lots of things change the scene without changing what gets saved. Left on `pending`, the
      // notebook would go on saying it has unsaved changes when it has none. Clear the ownership flags
      // too: this can be a no-op queued behind an in-flight save, and leaving its flag set would let a
      // later view-only mutation ride in on reactivation as though a writer had made it.
      this.discardNoopSave();
      return;
    }

    // From here these flags belong only to changes that arrive after this request starts. If the
    // request fails, its snapshot is merged back below so none of those earlier edits are lost.
    this.clearPendingEditOwnership();
    this.inFlight = true;
    this.inFlightTimeSettings = pendingTimeSettings !== undefined ? spec.timeSettings : undefined;
    this.inFlightCellTimeRangesEdited = cellTimeRangesEdited;
    this.setState({ status: 'saving', errorMessage: undefined, isConflict: false });

    // Read here rather than at the top: a notebook with no uid has not been created yet, and its first
    // write is what creates it. Everything either branch does afterwards is the same.
    const { uid } = this.scene.state;

    // Read in `finally` below, to stop it auto-retrying a conflict: that retry would still carry the
    // same stale savedResourceVersion this attempt just failed with, guaranteed to conflict again and
    // raise a second overwrite prompt on top of the one this attempt already raised.
    let hitConflict = false;

    this.inFlightSave = this.write(uid, spec)
      .then(({ generation, resourceVersion, cells: stored }) => {
        // The ids the server just gave cells go into the baseline before they go onto the cells, because
        // putting them on the cells changes what serializes: a baseline without them would read as an
        // edit and save the notebook again.
        const adopted = adoptedCellIds(
          spec.layout.spec.cells.map((item) => ({ element: item.spec.element.name, id: item.spec.id })),
          stored,
          cells
        );
        const written = adopted.size ? withCellIds(spec, cells, adopted) : spec;
        this.recordWritten(
          written,
          adopted.size ? JSON.stringify(written) : serialized,
          panels,
          cells,
          cellTimeRangesEdited
        );
        this.adoptCellIds(adopted);
        this.activeConflictPrompt = undefined;
        this.hasSavedOnce = true;
        this.savesLanded++;
        this.failedAttempts = 0;
        this.setState({
          // Something can have changed while this was in flight, and reporting it saved would claim
          // content that has not been written.
          status: this.changePending || this.saveAgainWhenIdle ? 'pending' : 'saved',
          errorMessage: undefined,
          // Only recorded when the server sent one. `NotebookPageStateManager` decides whether to reuse
          // its cached scene by comparing this, so a number we guessed could make it keep a stale one.
          ...(generation !== undefined ? { savedGeneration: generation } : {}),
          // Lets a caller that just wrote through this save (e.g. the mutation-api commands) report the
          // new revision directly, without a second, separately-racing read of its own. Unlike
          // savedGeneration above, this must be assigned unconditionally: setState merges, so omitting
          // the key on a save whose response carried none would leave an *earlier* save's revision in
          // place, and a reader has no way to tell that leftover apart from a genuinely fresh one.
          savedResourceVersion: resourceVersion,
          isConflict: false,
        });
      })
      .catch((error) => {
        // Leave the baseline alone, so the next comparison still sees a difference and tries again.
        this.pendingTimeSettings ??= pendingTimeSettings;
        for (const name of vizConfigsEdited) {
          this.vizConfigsEdited.add(name);
        }
        for (const cell of cellTimeRangesEdited) {
          this.cellTimeRangesEdited.add(cell);
        }
        this.editedByWriter ||= editedByWriter;
        this.failedAttempts += 1;
        const isConflict = error instanceof NotebookConflictError;
        hitConflict = isConflict;
        NotebookAnalytics.autosaveFailed(
          this.scene.state.uid ?? '',
          isConflict ? NOTEBOOK_AUTOSAVE_FAILED_REASON.CONFLICT : NOTEBOOK_AUTOSAVE_FAILED_REASON.WRITE_FAILED,
          this.failedAttempts
        );
        this.setState({
          status: 'error',
          errorMessage: isConflict
            ? // Doesn't tell the writer to reload: the prompt below offers "Save and overwrite" without
              // one, and reloading would actually lose these edits, since a failed write never advances
              // savedGeneration — the two would tell the writer to do opposite things.
              t('notebooks.autosave.error-conflict', 'Someone else saved this notebook first.')
            : error instanceof Error
              ? error.message
              : String(error),
          isConflict,
        });

        // A conflict has the overwrite prompt below to say what happened and what to do.
        if (!isConflict) {
          this.notifySaveFailed(error instanceof Error ? error.message : String(error));
        }

        // Not once stopped: the scene has deactivated (navigated away, tab closed), and this is the
        // teardown's own flush resolving after the fact. Publishing now would show this on whatever
        // page the user is on instead, with no route change left to come along and clear it.
        // Not when an overwrite is already chosen and queued behind this save: asking again would put a
        // question to the person after they answered it.
        if (isConflict && !this.stopped && !this.overwriteNextSave) {
          const notebookUid = this.scene.state.uid ?? '';
          const prompt = Symbol();
          this.activeConflictPrompt = prompt;
          appEvents.publish(
            new ShowConfirmModalEvent({
              title: t('notebooks.autosave.conflict-title', 'Someone else has updated this notebook'),
              text: t('notebooks.autosave.conflict-text', 'Would you still like to save this notebook?'),
              yesText: t('notebooks.autosave.conflict-confirm', 'Save and overwrite'),
              yesButtonVariant: 'destructive',
              noText: t('notebooks.autosave.conflict-cancel', 'Cancel'),
              onConfirm: () => {
                if (this.activeConflictPrompt === prompt && this.overwriteConflict()) {
                  NotebookAnalytics.autosaveConflictResolved(
                    notebookUid,
                    NOTEBOOK_AUTOSAVE_CONFLICT_RESOLUTION.OVERWRITE
                  );
                }
              },
              onDismiss: () => {
                if (this.activeConflictPrompt !== prompt) {
                  return;
                }
                this.activeConflictPrompt = undefined;
                NotebookAnalytics.autosaveConflictResolved(notebookUid, NOTEBOOK_AUTOSAVE_CONFLICT_RESOLUTION.CANCEL);
              },
            })
          );
        }
      })
      .finally(() => {
        this.inFlight = false;
        // A write that landed is in `savedTimeSettings` now, and one that failed put the flags back, so
        // either way these have nothing left to say.
        this.inFlightTimeSettings = undefined;
        this.inFlightCellTimeRangesEdited = new Set();
        // Cleared before the queued save runs, so that save can record its own request here.
        this.inFlightSave = undefined;
        if (this.saveAgainWhenIdle) {
          this.saveAgainWhenIdle = false;
          // Not after a conflict: that retry would still carry this attempt's same stale
          // savedResourceVersion, so it can only conflict again and raise a second overwrite prompt.
          // The edits that set this flag are not lost — they're already merged into the pending
          // change above, and the next real edit (or the prompt's own "Save and overwrite") saves them.
          // Unless an overwrite was already chosen for it: that retry skips the precondition, and
          // dropping it would leave a confirmed write unsent.
          const canSave = !this.suspended || document.visibilityState === 'hidden' || this.overwriteNextSave;
          if (canSave && (!hitConflict || this.overwriteNextSave)) {
            this.saveNow();
          }
        }
      });
  }

  /** The inline status only shows the reason in a tooltip, so the failure is also raised as a toast. */
  private notifySaveFailed(message: string): void {
    dispatch(notifyApp(createErrorNotification(t('notebooks.autosave.error-title', 'Notebook not saved'), message)));
  }

  /**
   * Writes the spec, creating the notebook if this is its first save.
   *
   * The uid is adopted onto the scene before this resolves, so a save queued behind this one updates the
   * notebook that was just created rather than creating a second. Only reached with something to write,
   * which is what stops a blank notebook nobody typed in from being created at all.
   */
  private write(
    uid: string | undefined,
    spec: NotebookSpec
  ): Promise<{ generation?: number; resourceVersion?: string; cells?: StoredCell[] }> {
    if (uid) {
      const overwrite = this.overwriteNextSave;
      this.overwriteNextSave = false;
      return updateNotebook(uid, spec, overwrite ? undefined : this.state.savedResourceVersion);
    }

    return createNotebook(spec).then(({ uid: created, generation, resourceVersion, cells: stored }) => {
      this.adoptingUid = true;
      try {
        this.scene.setState({ uid: created });
      } finally {
        this.adoptingUid = false;
      }
      NotebookAnalytics.created(created, this.entryPoint, spec.layout.spec.cells.length);
      return { generation, resourceVersion, cells: stored };
    });
  }

  /** Puts the ids the server gave cells on them, without that counting as an edit. */
  private adoptCellIds(adopted: ReadonlyMap<NotebookCellItem, string>): void {
    this.adoptingIds = true;
    try {
      for (const [cell, id] of adopted) {
        cell.setState({ id });
      }
    } finally {
      this.adoptingIds = false;
    }
  }
}

/**
 * The id the server gave each cell this save sent without one, read off what it stored.
 *
 * Matched by position: the server never reorders or drops layout items, and `cells` is the list the
 * spec was built from. Position rather than element name, because two cells can share a name. Anything
 * that does not line up (a different count, a different element at an index) adopts nothing, which is
 * what a server that does not know about ids looks like too.
 */
function adoptedCellIds(
  sent: StoredCell[],
  storedItems: StoredCell[] | undefined,
  cells: NotebookCellItem[]
): Map<NotebookCellItem, string> {
  const adopted = new Map<NotebookCellItem, string>();
  if (!storedItems || storedItems.length !== sent.length || cells.length !== sent.length) {
    return adopted;
  }

  sent.forEach((item, index) => {
    const { id, element } = storedItems[index];
    if (!id || item.id || element !== item.element) {
      return;
    }
    adopted.set(cells[index], id);
  });
  return adopted;
}

/**
 * The spec that was sent, with the ids the server gave added. Keys are written in the order
 * `NotebookLayoutManager.serialize` writes them, because the baseline is compared as a string.
 */
function withCellIds(
  spec: NotebookSpec,
  cells: NotebookCellItem[],
  adopted: ReadonlyMap<NotebookCellItem, string>
): NotebookSpec {
  const items = spec.layout.spec.cells.map((item, index) => {
    const id = adopted.get(cells[index]);
    if (!id) {
      return item;
    }
    const { element, ...rest } = item.spec;
    return { ...item, spec: { element, id, ...rest } };
  });
  return { ...spec, layout: { ...spec.layout, spec: { ...spec.layout.spec, cells: items } } };
}

/**
 * The element whose viz config a state change just altered, if it was one. Matched back through the
 * cell, because the element name lives there and a VizPanel does not carry one.
 */
function changedVizConfigElement(payload: SceneObjectStateChangedPayload, scene: NotebookScene): string | undefined {
  const { changedObject, partialUpdate, prevState, newState } = payload;

  if (!('fieldConfig' in partialUpdate) && !('options' in partialUpdate)) {
    return undefined;
  }

  // A panel rewrites its own options and field config when its plugin loads, to apply that plugin's
  // defaults, and sets the plugin id and version in the same breath. Switching a panel to another
  // visualization is that same write, because `changePluginType` loads the new plugin to do it, so
  // the two cannot be told apart by what they set. Whether the id moved is what separates them.
  if (('pluginId' in partialUpdate || 'pluginVersion' in partialUpdate) && !changedPluginType(prevState, newState)) {
    return undefined;
  }

  return scene.state.body.state.cells.find((cell) => cell.state.body === changedObject)?.state.elementName;
}

/** Whether a panel state change swapped the panel's plugin, rather than loading the one it already had. */
function changedPluginType(prevState: SceneObjectState, newState: SceneObjectState): boolean {
  return 'pluginId' in prevState && 'pluginId' in newState && prevState.pluginId !== newState.pluginId;
}

/**
 * The viz config of every panel in a spec, by element name. Library panels are left out: they
 * serialize as a reference to the shared panel and carry no viz config of their own.
 */
function collectVizConfigs(spec: NotebookSpec): Map<string, PanelKind['spec']['vizConfig']> {
  const configs = new Map<string, PanelKind['spec']['vizConfig']>();

  for (const [name, element] of Object.entries(spec.elements)) {
    if (element.kind === 'Panel') {
      configs.set(name, element.spec.vizConfig);
    }
  }

  return configs;
}

/** The current panel instance for every element name, used to distinguish deletion and name reuse. */
function collectVizPanels(scene: NotebookScene): Map<string, VizPanel> {
  const panels = new Map<string, VizPanel>();

  for (const cell of scene.state.body.state.cells) {
    if (cell.state.body) {
      panels.set(cell.state.elementName, cell.state.body);
    }
  }

  return panels;
}

function collectCellTimeRangesFromSpec(
  spec: NotebookSpec,
  cells: NotebookCellItem[]
): Map<NotebookCellItem, CellTimeRangeSpec | undefined> {
  const ranges = new Map<NotebookCellItem, CellTimeRangeSpec | undefined>();

  for (const cell of cells) {
    const element = spec.elements[cell.state.elementName];
    const queryOptions = element?.kind === 'Panel' ? element.spec.data.spec.queryOptions : undefined;
    ranges.set(
      cell,
      queryOptions?.timeFrom && queryOptions?.timeTo
        ? { from: queryOptions.timeFrom, to: queryOptions.timeTo }
        : undefined
    );
  }

  return ranges;
}

/**
 * The cell whose own time range a state change just altered, if it was one — either toggling the
 * override on/off or dragging the picker while one is active. Mirrors `changesTimeSettings`.
 */
export function changedCellTimeRange(
  payload: SceneObjectStateChangedPayload,
  scene: NotebookScene
): NotebookCellItem | undefined {
  const { changedObject, partialUpdate } = payload;

  for (const cell of scene.state.body.state.cells) {
    if (changedObject === cell && '$timeRange' in partialUpdate) {
      return cell;
    }
    // A relative range ticks its own `value` on activation/refresh, on the same object — that's
    // not an edit, so only 'from'/'to' actually changing counts as one.
    if (
      cell.state.$timeRange &&
      changedObject === cell.state.$timeRange &&
      ('from' in partialUpdate || 'to' in partialUpdate)
    ) {
      return cell;
    }
  }

  return undefined;
}

/** The panel state a reader can change without editing the notebook. */
function panelVizConfigState(state: SceneObjectState): PanelVizConfigState | undefined {
  if (!isVizPanelState(state)) {
    return undefined;
  }

  return {
    pluginId: state.pluginId,
    pluginVersion: state.pluginVersion,
    options: state.options,
    fieldConfig: state.fieldConfig,
  };
}

function isVizPanelState(state: SceneObjectState): state is VizPanel['state'] {
  return 'pluginId' in state && typeof state.pluginId === 'string' && 'options' in state && 'fieldConfig' in state;
}

/**
 * Whether a state change was a change to the notebook's time settings.
 *
 * `buildTimeSettingsSpec` reads them from these three places, so all three have to be named here: one left
 * out is one whose edits get thrown away as if a reader had made them.
 */
export function changesTimeSettings(payload: SceneObjectStateChangedPayload, scene: NotebookScene): boolean {
  const { changedObject } = payload;
  const { $timeRange, timePicker, refreshPicker } = scene.state;

  return changedObject === $timeRange || changedObject === timePicker || changedObject === refreshPicker;
}
