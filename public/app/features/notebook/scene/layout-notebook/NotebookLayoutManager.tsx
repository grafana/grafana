import { css, cx } from '@emotion/css';
import { DragDropContext, Droppable, type DragStart, type DragUpdate, type DropResult } from '@hello-pangea/dnd';
import { isEqual } from 'lodash';
import { useCallback, useEffect, useRef, useState } from 'react';

import { AppEvents, CoreApp, type GrafanaTheme2, type PanelPluginVisualizationSuggestion } from '@grafana/data';
import { clearCustomFieldConfig } from '@grafana/data/internal';
import { t, Trans } from '@grafana/i18n';
import {
  sceneGraph,
  SceneObjectBase,
  VizPanel,
  type SceneComponentProps,
  type SceneObject,
  type SceneObjectState,
  type SceneQueryRunner,
} from '@grafana/scenes';
import { type DataQuery } from '@grafana/schema';
import { Icon, Stack, Text, useStyles2 } from '@grafana/ui';
import { appEvents } from 'app/core/app_events';
import { getUpdatedHoverHeader } from 'app/features/dashboard-scene/scene/panel-timerange/utils';
import { type DashboardLayoutManager } from 'app/features/dashboard-scene/scene/types/DashboardLayoutManager';
import { type LayoutRegistryItem } from 'app/features/dashboard-scene/scene/types/LayoutRegistryItem';
import { buildVizPanelState } from 'app/features/dashboard-scene/serialization/layoutSerializers/utils';
import { dashboardSceneGraph, type PanelIdGenerator } from 'app/features/dashboard-scene/utils/dashboardSceneGraph';
import { getQueryRunnerFor } from 'app/features/dashboard-scene/utils/getQueryRunnerFor';
import { getVizSuggestionForQuery } from 'app/features/dashboard-scene/utils/getVizSuggestionForQuery';
import { isLibraryPanel } from 'app/features/dashboard-scene/utils/utils';
import { getVizPanelKeyForPanelId } from 'app/features/dashboard-scene/utils/utils-panels';
import { useQueryLibraryContext } from 'app/features/explore/QueryLibrary/QueryLibraryContext';
import { ShowConfirmModalEvent } from 'app/types/events';

import { NotebookAnalytics } from '../../analytics/main';
import { NOTEBOOK_BLOCK_INSERT_VIA, type NotebookBlockInsertVia } from '../../analytics/types';
import { mintElementName } from '../../elementName';
import {
  type CellContentKind,
  defaultCodeCellContentKind,
  defaultMarkdownCellContentKind,
  defaultVisualizationPanelKind,
  type NotebookLayoutItemKind,
  type NotebookLayoutKind,
} from '../../types';
import { NOTEBOOK_EDIT_KIND, type NotebookEditAction, type NotebookEditHistory } from '../NotebookEditHistory';
import { cellsHiddenBySection, useNotebookSidebar } from '../NotebookSidebarContext';
import { isNotebookScene } from '../isNotebookScene';

import { NotebookCellItem } from './NotebookCellItem';
import { NotebookDocumentHeader } from './NotebookDocumentHeader';
import { isDiscardableContent, isEmptyMarkdown } from './cellEmptiness';
import { buildCellSceneTimeRange, type CellTimeRangeSpec } from './cellTimeRange';
import { type NotebookBlockType } from './edit/NotebookBlockTypeMenu';
import { getCellDropIndicator, NotebookCellFrame, type NotebookDragState } from './edit/NotebookCellFrame';
import { NotebookFooterAddCell } from './edit/NotebookFooterAddCell';
import {
  NOTEBOOK_CELL_CONTROLS_CLASS,
  NOTEBOOK_CELL_CONTROLS_PINNED_CLASS,
  NOTEBOOK_CELL_FRAME_CLASS,
} from './edit/cellClassNames';
import { setQueryRunnerQueries } from './setQueryRunnerQueries';

interface NotebookLayoutManagerState extends SceneObjectState {
  cells: NotebookCellItem[];
  // Seeded by the notebook loader from the same spec fields as NotebookScene, so the document
  // header renders without reaching up to the parent. Read them off the scene once editing lands,
  // or the two copies drift.
  title?: string;
  tags?: string[];
  /**
   * Mirrors the scene's edit mode, pushed down by editModeChanged rather than read off the parent:
   * reaching up to the notebook scene pulls the dashboard-scene module graph into the layout and
   * reintroduces the dependency cycle.
   */
  isEditing?: boolean;
  /**
   * Set only by NotebookRenderPage. On screen the time picker already shows the range; a PDF has no
   * picker, so the header carries it instead.
   */
  showTimeRange?: boolean;
}

// Keep typing useful to undo without storing every keystroke as a separate action.
const CONTENT_EDIT_COALESCE_MS = 800;

/**
 * Stable class on the document column, alongside its generated one. Hand-written so the PDF export
 * can reach it from a global rule (see NotebookScene): the column's reading-width padding is there
 * to keep prose comfortable on a wide screen, and on a page it only double-counts the page's own
 * margin, leaving the document needlessly narrow.
 */
export const NOTEBOOK_DOCUMENT_CLASS = 'notebook-document';

interface PendingContentEdit {
  elementName: string;
  before: CellContentKind;
  after: CellContentKind;
  action: NotebookEditAction;
  timer?: ReturnType<typeof setTimeout>;
}

// Query text edits coalesce the same way content typing does — see setCellQueries. Scoped by cell
// identity rather than elementName: unlike narrative content, no two cells ever share one query
// runner, so there's no sibling-fanout step to mirror from applyCellContent.
interface PendingQueriesEdit {
  cell: NotebookCellItem;
  runner: SceneQueryRunner;
  before: DataQuery[];
  after: DataQuery[];
  action: NotebookEditAction;
  timer?: ReturnType<typeof setTimeout>;
}

interface PendingPanelTitleEdit {
  elementName: string;
  before: string;
  after: string;
  action: NotebookEditAction;
}

export class NotebookLayoutManager
  extends SceneObjectBase<NotebookLayoutManagerState>
  implements DashboardLayoutManager<{}, NotebookLayoutKind>
{
  public static Component = NotebookLayoutManagerRenderer;
  public readonly isDashboardLayoutManager = true;
  // Lets a cell find the manager that owns it without importing this class — see
  // isNotebookLayoutManager for why that import direction has to stay closed.
  public readonly isNotebookLayoutManager = true;

  public static readonly descriptor: LayoutRegistryItem = {
    get name() {
      return t('dashboard.notebook-layout.name', 'Notebook');
    },
    get description() {
      return t('dashboard.notebook-layout.description', 'A vertical sequence of panels, text, and code cells');
    },
    id: 'NotebookLayout',
    createFromLayout: NotebookLayoutManager.createFromLayout,
    isGridLayout: false,
    icon: 'list-ul',
  };

  public readonly descriptor = NotebookLayoutManager.descriptor;

  private pendingContentEdit?: PendingContentEdit;
  private pendingQueriesEdit?: PendingQueriesEdit;
  private pendingPanelTitleEdit?: PendingPanelTitleEdit;
  private pendingVizChanges = new Map<string, Promise<void>>();

  public constructor(state: NotebookLayoutManagerState) {
    super(state);
    this.state.cells.forEach((cell) => cell.setPanelTitleEditing(Boolean(state.isEditing)));

    // Typing is grouped into one undo step that sits in a field until the typing stops. Without this,
    // closing the notebook mid-word would leave that step behind, and the next typing would join it.
    this.addActivationHandler(() => {
      return () => this.commitPendingEdits();
    });
  }

  /**
   * The scene above owns the history, so reading it here means nothing has to hand it over again when
   * the scene swaps its body. Editing a manager with no scene above it still works, the changes are
   * just not recorded.
   */
  private get editHistory(): NotebookEditHistory | undefined {
    return this.notebookScene?.editHistory;
  }

  /**
   * The scene owns the tags - it is what the save model reads - so the header's edits are forwarded up
   * to it rather than applied here. A notebook rendered without a scene above it silently keeps its
   * tags read-only.
   */
  public setTagsFromHeader(tags: string[]): void {
    this.notebookScene?.onTagsChange(tags);
  }

  /**
   * The title is forwarded up for the same reason the tags are: the scene owns it, and it is what the
   * save model reads. A notebook rendered without a scene above it keeps its title read-only.
   */
  public setTitleFromHeader(title: string): void {
    this.notebookScene?.onTitleChange(title);
  }

  /**
   * Walked rather than imported: taking NotebookScene as a value would have this file and that one
   * import each other, which is the cycle this layout is arranged to avoid - hence the brand check.
   *
   * Undefined is a real answer, not a failure. duplicate(), the deserializer and this class's own
   * tests all build a manager with no scene above it, and both readers below treat that as "nothing
   * to tell" rather than an error.
   */
  private get notebookScene() {
    let parent = this.parent;

    while (parent) {
      if (isNotebookScene(parent)) {
        return parent;
      }
      parent = parent.parent;
    }

    return undefined;
  }

  /**
   * Reports a block somebody chose to insert. Nothing goes out for a manager with no scene above it,
   * which has no notebook to name.
   */
  private reportBlockInserted(blockType: NotebookBlockType, via: NotebookBlockInsertVia): void {
    const scene = this.notebookScene;
    if (scene) {
      NotebookAnalytics.blockInserted(scene.state.uid ?? '', blockType, via);
    }
  }

  /**
   * The cells that are part of the notebook, as opposed to the ones that are part of the editor.
   *
   * Editing keeps an empty block at the bottom ready to type in (see appendSystemCell), and nothing
   * about it came from the person editing. Saving it wrote an empty paragraph into notebooks that were
   * only opened, and it would have created a notebook out of a blank page nobody typed in.
   *
   * Only the last one, and only when it is empty: an empty block anywhere else is one somebody left
   * there on purpose. Unless nothing else is real either: clearing or undoing what was typed can
   * leave two empty cells and no content at all, and a notebook in that state is still blank.
   */
  public contentCells(): NotebookCellItem[] {
    const { cells } = this.state;
    const last = cells[cells.length - 1];
    const withoutTrailingSlot = last && isEmptyMarkdown(last.state.content) ? cells.slice(0, -1) : cells;

    return withoutTrailingSlot.every((cell) => isEmptyMarkdown(cell.state.content)) ? [] : withoutTrailingSlot;
  }

  // Serialization lives here instead of in a helper file, so that this file never has to import the
  // serializer. If both files imported each other they would form a cycle, which is what this layout
  // avoids. The serializer still imports this class to build it when reading a notebook, one way only.
  public serialize(): NotebookLayoutKind {
    const cells: NotebookLayoutItemKind[] = this.contentCells().map((cell) => ({
      kind: 'NotebookLayoutItem',
      spec: {
        element: { kind: 'ElementReference', name: cell.state.elementName },
        // Only sent once the server has given the cell one: an empty id would read as a new cell.
        ...(cell.state.id ? { id: cell.state.id } : {}),
        source: cell.state.source,
        // Only write `collapsed` when it has a value, so a notebook that never had it does not gain it.
        ...(cell.state.collapsed !== undefined ? { collapsed: cell.state.collapsed } : {}),
      },
    }));

    return { kind: 'NotebookLayout', spec: { cells } };
  }

  // Only panel cells hold a viz panel. Text and code cells are just content, and the rest of the
  // scene (the query runner, the edit tools) is meant not to see them.
  public getVizPanels(): VizPanel[] {
    return this.state.cells.map((cell) => cell.state.body).filter((body): body is VizPanel => body !== undefined);
  }

  /**
   * The scene calls this when the mode flips. Recording it here rather than reaching up to the
   * NotebookScene keeps the import one-directional — the scene only type-imports this manager.
   */
  public editModeChanged(isEditing: boolean): void {
    this.setState({ isEditing });
    this.state.cells.forEach((cell) => cell.setPanelTitleEditing(isEditing));
    for (const panel of this.getVizPanels()) {
      panel.setState({
        hoverHeader: isEditing ? false : getUpdatedHoverHeader(panel.state.title, panel.state.$timeRange?.state),
      });
    }
  }

  /** Refreshes the header's copy of the tags. NotebookScene owns them and pushes on every change. */
  public setTags(tags: string[] | undefined): void {
    this.setState({ tags });
  }

  /** Refreshes the header's copy of the title, pushed by NotebookScene exactly as setTags is. */
  public setTitle(title: string | undefined): void {
    this.setState({ title });
  }

  /**
   * Applies narrative content to every cell referencing the same element.
   *
   * Two layout items may legally reference one element, and the deserializer gives each its own
   * cell — two views of one thing. serialize() collapses them back into a single elements[name]
   * entry where the last cell processed wins, so updating only the edited cell loses the edit
   * outright whenever an unedited duplicate follows it.
   *
   * It lives on the manager because that is what owns `cells`; a cell cannot see its siblings.
   *
   * Also maintains the "always one more empty block ready" invariant: the moment the trailing cell —
   * and only the trailing cell — stops being empty, a fresh empty one takes its place at the tail, so
   * the reader never has to explicitly ask for the next block just to keep typing. Gated on the
   * *transition* (was empty, now isn't), not merely "is non-empty", so this doesn't append again on
   * every subsequent keystroke into what is now a real, settled cell — checked once here, against the
   * state from before this specific edit, rather than inside applyCellContent below, which also runs
   * on every coalesced keystroke of the same edit and on undo/redo replay.
   */
  public setCellContent = (target: NotebookCellItem, content: CellContentKind): void => {
    const previous = target.state.content;
    if (!previous || isEqual(previous, content)) {
      return;
    }

    const wasEmpty = isEmptyMarkdown(previous);
    const index = this.state.cells.indexOf(target);

    const pending = this.pendingContentEdit;
    if (pending?.elementName === target.state.elementName) {
      this.extendContentEdit(pending, content);
    } else {
      this.commitContentEdits();
      this.startContentEdit(target.state.elementName, previous, content);
    }

    if (wasEmpty && !isEmptyMarkdown(content) && index === this.state.cells.length - 1) {
      this.appendSystemCell(this.state.cells.length);
    }
  };

  /**
   * Adds a change to the edit already being typed, so a run of key presses is one undo step.
   *
   * Typing back to where the edit started leaves nothing to undo, so the action is taken off the
   * history rather than left there doing nothing.
   */
  private extendContentEdit(edit: PendingContentEdit, content: CellContentKind): void {
    this.applyCellContent(edit.elementName, content);
    edit.after = structuredClone(content);

    if (isEqual(edit.before, edit.after)) {
      this.editHistory?.discard(edit.action);
      this.finishContentEdit(edit);
      return;
    }

    this.scheduleContentEditCommit(edit);
  }

  private startContentEdit(elementName: string, previous: CellContentKind, content: CellContentKind): void {
    const after = structuredClone(content);
    const history = this.editHistory;
    if (!history) {
      this.applyCellContent(elementName, after);
      return;
    }

    // perform and undo read `edit` when they run, not now: extendContentEdit keeps changing `after`
    // while typing continues, and the last value is the one to redo. Both stop the grouping first, so
    // undoing while typing also ends the edit it undoes.
    const edit: PendingContentEdit = {
      elementName,
      before: structuredClone(previous),
      after,
      action: {
        label: t('notebooks.history.edit-block', 'Edit block'),
        kind: NOTEBOOK_EDIT_KIND.EDIT,
        perform: () => {
          this.finishContentEdit(edit);
          this.applyCellContent(edit.elementName, edit.after);
        },
        undo: () => {
          this.finishContentEdit(edit);
          this.applyCellContent(edit.elementName, edit.before);
        },
      },
    };

    this.pendingContentEdit = edit;
    this.applyCellContent(edit.elementName, edit.after);
    history.record(edit.action);
    this.scheduleContentEditCommit(edit);
  }

  public commitContentEdits(): void {
    if (this.pendingContentEdit) {
      this.finishContentEdit(this.pendingContentEdit);
    }
  }

  private scheduleContentEditCommit(edit: PendingContentEdit): void {
    clearTimeout(edit.timer);
    edit.timer = setTimeout(() => this.finishContentEdit(edit), CONTENT_EDIT_COALESCE_MS);
  }

  private finishContentEdit(edit: PendingContentEdit): void {
    clearTimeout(edit.timer);
    if (this.pendingContentEdit === edit) {
      this.pendingContentEdit = undefined;
    }
  }

  private applyCellContent(elementName: string, content: CellContentKind): void {
    for (const cell of this.state.cells) {
      // Panel cells carry no content and must not gain any.
      if (cell.state.content && cell.state.elementName === elementName) {
        cell.setState({ content });
      }
    }
  }

  private getQueryRunnerForCell(cell: NotebookCellItem): SceneQueryRunner | undefined {
    return getQueryRunnerFor(cell.state.body);
  }

  public setCellQueries = (cell: NotebookCellItem, queries: DataQuery[]): void => {
    const runner = this.getQueryRunnerForCell(cell);
    if (!runner || isEqual(runner.state.queries, queries)) {
      return;
    }

    const pending = this.pendingQueriesEdit;
    if (pending?.cell === cell) {
      this.extendQueriesEdit(pending, queries);
    } else {
      this.commitQueriesEdits();
      this.startQueriesEdit(cell, runner, runner.state.queries, queries);
    }
  };

  private extendQueriesEdit(edit: PendingQueriesEdit, queries: DataQuery[]): void {
    setQueryRunnerQueries(edit.runner, queries);
    edit.after = queries;

    if (isEqual(edit.before, edit.after)) {
      this.editHistory?.discard(edit.action);
      this.finishQueriesEdit(edit);
      return;
    }

    this.scheduleQueriesEditCommit(edit);
  }

  private startQueriesEdit(
    cell: NotebookCellItem,
    runner: SceneQueryRunner,
    before: DataQuery[],
    queries: DataQuery[]
  ): void {
    const history = this.editHistory;
    if (!history) {
      setQueryRunnerQueries(runner, queries);
      return;
    }

    // perform and undo read `edit` when they run, not now — see startContentEdit's own comment on why.
    const edit: PendingQueriesEdit = {
      cell,
      runner,
      before,
      after: queries,
      action: {
        label: t('notebooks.history.edit-query', 'Edit query'),
        kind: NOTEBOOK_EDIT_KIND.EDIT,
        perform: () => {
          this.finishQueriesEdit(edit);
          setQueryRunnerQueries(edit.runner, edit.after);
        },
        undo: () => {
          this.finishQueriesEdit(edit);
          setQueryRunnerQueries(edit.runner, edit.before);
        },
      },
    };

    this.pendingQueriesEdit = edit;
    setQueryRunnerQueries(runner, edit.after);
    history.record(edit.action);
    this.scheduleQueriesEditCommit(edit);
  }

  public commitQueriesEdits(): void {
    if (this.pendingQueriesEdit) {
      this.finishQueriesEdit(this.pendingQueriesEdit);
    }
  }

  private scheduleQueriesEditCommit(edit: PendingQueriesEdit): void {
    clearTimeout(edit.timer);
    edit.timer = setTimeout(() => this.finishQueriesEdit(edit), CONTENT_EDIT_COALESCE_MS);
  }

  private finishQueriesEdit(edit: PendingQueriesEdit): void {
    clearTimeout(edit.timer);
    if (this.pendingQueriesEdit === edit) {
      this.pendingQueriesEdit = undefined;
    }
  }

  /** Discrete, one-shot query-array mutation: add/remove/duplicate a row, or switch its datasource. */
  public runQueryEdit(cell: NotebookCellItem, label: string, queries: DataQuery[]): void {
    const runner = this.getQueryRunnerForCell(cell);
    if (!runner || isEqual(runner.state.queries, queries)) {
      return;
    }

    const before = runner.state.queries;
    this.executeEdit({
      label,
      kind: NOTEBOOK_EDIT_KIND.EDIT,
      perform: () => setQueryRunnerQueries(runner, queries),
      undo: () => setQueryRunnerQueries(runner, before),
    });
  }

  public setCellTimeRange(cell: NotebookCellItem, spec: CellTimeRangeSpec | undefined): void {
    const panel = cell.state.body;
    const before = { $timeRange: cell.state.$timeRange, panelTimeRange: panel?.state.$timeRange };
    const after = {
      $timeRange: spec ? buildCellSceneTimeRange(spec.from, spec.to) : undefined,
      panelTimeRange: undefined,
    };

    const apply = (state: typeof before) => {
      cell.setState({ $timeRange: state.$timeRange });
      panel?.setState({ $timeRange: state.panelTimeRange });
      getQueryRunnerFor(panel)?.runQueries();
    };

    if (!this.state.isEditing) {
      apply(after);
      return;
    }

    this.executeEdit({
      label: spec
        ? t('notebooks.history.set-cell-time-range', 'Set panel time range')
        : t('notebooks.history.reset-cell-time-range', 'Use notebook time range'),
      kind: NOTEBOOK_EDIT_KIND.EDIT,
      perform: () => apply(after),
      undo: () => apply(before),
    });
  }

  public setPanelTitle(cell: NotebookCellItem, title: string): void {
    const panel = cell.state.body;
    if (!panel || isLibraryPanel(panel) || panel.state.title === title) {
      return;
    }

    const elementName = cell.state.elementName;
    const pending = this.pendingPanelTitleEdit;
    if (pending?.elementName === elementName) {
      pending.after = title;
      this.applyPanelTitle(elementName, title);
      if (pending.before === title) {
        this.editHistory?.discard(pending.action);
        this.pendingPanelTitleEdit = undefined;
      }
      return;
    }

    this.commitPendingEdits();
    const history = this.editHistory;
    if (!history) {
      this.applyPanelTitle(elementName, title);
      return;
    }

    const edit: PendingPanelTitleEdit = {
      elementName,
      before: panel.state.title,
      after: title,
      action: {
        label: t('notebooks.history.rename-panel', 'Rename panel'),
        kind: NOTEBOOK_EDIT_KIND.EDIT,
        perform: () => {
          this.commitPanelTitleEdit();
          this.applyPanelTitle(edit.elementName, edit.after);
        },
        undo: () => {
          this.commitPanelTitleEdit();
          this.applyPanelTitle(edit.elementName, edit.before);
        },
      },
    };
    this.pendingPanelTitleEdit = edit;
    this.applyPanelTitle(elementName, title);
    history.record(edit.action);
  }

  public commitPanelTitleEdit(): void {
    this.pendingPanelTitleEdit = undefined;
  }

  private applyPanelTitle(elementName: string, title: string): void {
    for (const cell of this.state.cells) {
      if (cell.state.elementName === elementName && cell.state.body) {
        cell.state.body.setState({
          title,
          hoverHeader: this.state.isEditing
            ? false
            : getUpdatedHoverHeader(title, cell.state.body.state.$timeRange?.state),
        });
      }
    }
  }

  public async changePanelVisualization(
    cell: NotebookCellItem,
    suggestion: PanelPluginVisualizationSuggestion
  ): Promise<void> {
    if (!cell.state.body || isLibraryPanel(cell.state.body)) {
      return;
    }

    this.commitPendingEdits();
    const elementName = cell.state.elementName;
    let panels: VizPanel[] = [];
    const wasEditing = this.notebookScene?.state.isEditing;
    let before: Array<ReturnType<typeof snapshotVisualization>> = [];
    let after: Array<ReturnType<typeof snapshotVisualization>> = [];
    let failed = false;
    const history = this.editHistory;
    const replay = (getSnapshots: () => typeof before) => {
      const wasEditing = this.notebookScene?.state.isEditing;
      void this.enqueueVizChange(elementName, async () => {
        if (failed) {
          return;
        }
        let previous: typeof before = [];
        try {
          previous = panels.map(snapshotVisualization);
          await applyVisualizations(panels, getSnapshots());
        } catch {
          failed = true;
          const restored =
            previous.length === panels.length &&
            (await applyVisualizations(panels, previous).then(
              () => true,
              () => false
            ));
          history?.discard(action);
          appEvents.emit(AppEvents.alertError, [
            restored
              ? t(
                  'notebooks.history.visualization-replay-error',
                  'Could not restore visualization. Try selecting the visualization again.'
                )
              : t(
                  'notebooks.history.visualization-rollback-error',
                  'Could not restore visualization. Check the panel before saving.'
                ),
          ]);
          return;
        }
        this.notebookScene?.autosave.markVisualizationEdited(elementName, wasEditing);
      });
    };
    const action: NotebookEditAction = {
      label: t('notebooks.history.change-visualization', 'Change visualization'),
      kind: NOTEBOOK_EDIT_KIND.EDIT,
      perform: () => replay(() => after),
      undo: () => replay(() => before),
    };
    history?.record(action);

    try {
      await this.enqueueVizChange(elementName, async () => {
        panels = this.state.cells
          .filter((candidate) => candidate.state.elementName === elementName)
          .map((candidate) => candidate.state.body)
          .filter((panel): panel is VizPanel => Boolean(panel));
        before = panels.map(snapshotVisualization);
        const results = await Promise.allSettled(
          panels.map(async (panel) => {
            const fieldConfig = clearCustomFieldConfig(panel.state.fieldConfig);
            const options = suggestion.options && structuredClone(suggestion.options);
            const nextFieldConfig = structuredClone({
              ...(suggestion.fieldConfig ?? fieldConfig),
              overrides: fieldConfig.overrides,
            });
            await panel.changePluginType(
              suggestion.pluginId,
              structuredClone(options),
              structuredClone(nextFieldConfig)
            );
            if (options) {
              panel.onOptionsChange(options, true);
            }
            if (suggestion.fieldConfig) {
              panel.onFieldConfigChange(nextFieldConfig, true);
            }
          })
        );
        const failure = results.find((result) => result.status === 'rejected');
        if (failure) {
          failed = true;
          await applyVisualizations(panels, before);
          throw failure.reason;
        }
        after = panels.map(snapshotVisualization);
      });
    } catch (error) {
      history?.discard(action);
      throw error;
    }

    if (isEqual(before, after)) {
      history?.discard(action);
    } else {
      this.notebookScene?.autosave.markVisualizationEdited(elementName, wasEditing);
    }
  }

  private enqueueVizChange(elementName: string, change: () => Promise<void>): Promise<void> {
    const result = (this.pendingVizChanges.get(elementName) ?? Promise.resolve()).then(change);
    const settled = result.then(
      () => {},
      () => {}
    );
    this.pendingVizChanges.set(elementName, settled);
    void settled.then(() => {
      if (this.pendingVizChanges.get(elementName) === settled) {
        this.pendingVizChanges.delete(elementName);
      }
    });
    return result;
  }

  public whenVizChangesSettled(): Promise<string[]> | undefined {
    const pending = [...this.pendingVizChanges.entries()];
    return pending.length
      ? Promise.all(pending.map(([, change]) => change)).then(() => pending.map(([name]) => name))
      : undefined;
  }

  public hasPendingVizChanges(): boolean {
    return this.pendingVizChanges.size > 0;
  }

  /**
   * Converts `cell`'s content to `type` in place — the trailing-slot markdown cell's "/" menu (see
   * NotebookCellRenderer) uses this rather than inserting a separate new cell the way the add-block
   * menu does, since the cell picking from that menu already exists and is already empty.
   *
   * Paragraph's starter content is already empty markdown, the same shape an unclaimed trailing
   * slot has. setCellContent treats that as a no-op, so without the check below the slot would
   * never be claimed and no replacement would appear — unlike Heading ("# ") or Code, whose
   * starter content actually differs. The "/" menu does not hit this: typing "/" has already
   * claimed the slot before convertCell runs.
   */
  public convertCell(cell: NotebookCellItem, type: NotebookBlockType, via?: NotebookBlockInsertVia): void {
    // Reported when the pick is made, before the early returns below: picking Paragraph on an empty
    // paragraph changes nothing, and it is still a block somebody asked for.
    if (via) {
      this.reportBlockInserted(type, via);
    }

    if (type === 'visualization') {
      this.convertCellToPanel(cell);
      return;
    }

    const content = contentForBlockType(type);
    if (!content) {
      return;
    }

    if (isEqual(cell.state.content, content)) {
      const index = this.state.cells.indexOf(cell);
      if (index !== -1 && index === this.state.cells.length - 1 && isEmptyMarkdown(content)) {
        this.appendSystemCell(this.state.cells.length);
      }
      return;
    }

    this.setCellContent(cell, content);
  }

  /**
   * Turns an existing narrative cell into a panel cell in place, for the "/" menu's Visualization pick
   * — addCell's own buildPanelCell builds the fresh-insert equivalent. Bypasses setCellContent's
   * content-diffing undo/coalescing machinery, which is built around comparing two CellContentKind
   * values and doesn't apply to a content -> body transition.
   */
  private convertCellToPanel(cell: NotebookCellItem, panel: VizPanel = this.buildVisualizationPanel()): void {
    const previousContent = cell.state.content;
    const previousElementName = cell.state.elementName;
    // A sibling cell may legally still reference previousElementName (see onContentChange); give the
    // converted cell a fresh one only then, so serialize() doesn't collapse both into one entry.
    const hasSharedName = this.state.cells.some(
      (other) => other !== cell && other.state.elementName === previousElementName
    );
    const elementName = hasSharedName ? this.nextElementName(previousElementName) : previousElementName;

    this.executeEdit({
      label: t('notebooks.history.add-block', 'Add block'),
      // Not ADD_CELL: this turns a cell that is already there into a panel, it inserts nothing. The
      // label describes what undo does, which is to put the markdown back.
      kind: NOTEBOOK_EDIT_KIND.EDIT,
      perform: () => cell.setElementBody(panel, elementName),
      undo: () => cell.setState({ body: undefined, content: previousContent, elementName: previousElementName }),
    });
  }

  /** A fresh, unconfigured Panel VizPanel — shared by buildCellFor (insert) and convertCellToPanel. */
  private buildVisualizationPanel(): VizPanel {
    const nextId = dashboardSceneGraph.getPanelIdGenerator(this);
    const state = buildVizPanelState(defaultVisualizationPanelKind(), nextId());
    return new VizPanel({ ...state, hoverHeader: this.state.isEditing ? false : state.hoverHeader });
  }

  /**
   * Reorders a cell, mirroring RowsLayoutManager.moveRow. The cell objects move rather than being
   * rebuilt, so a panel cell keeps its VizPanel and its already-fetched data across the move.
   */
  public moveCell(fromIndex: number, toIndex: number) {
    const cell = this.state.cells[fromIndex];
    if (!cell || fromIndex === toIndex || toIndex < 0 || toIndex >= this.state.cells.length) {
      return;
    }

    this.executeEdit({
      label: t('notebooks.history.move-block', 'Move block'),
      kind: NOTEBOOK_EDIT_KIND.MOVE_CELL,
      perform: () => this.moveCellTo(cell, toIndex),
      undo: () => this.moveCellTo(cell, fromIndex),
    });
  }

  /**
   * Builds the cell a given block type inserts, and clamps `index` to the current cells length —
   * shared by `addCell` (a reader-initiated, undoable insert) and `appendSystemCell` (the "always one
   * more empty block ready" invariant's own automatic appends, which must stay off the undo stack:
   * they're bookkeeping the notebook performs on the reader's behalf, not a distinct action anyone
   * asked for).
   *
   * Visualization is the one block type that builds a `body` (a real Panel VizPanel) rather than
   * `content` — see buildVisualizationPanel and this file's own header comment on why a query-first
   * cell is a Panel element, not a bespoke content kind.
   */
  private buildCellFor(
    type: NotebookBlockType,
    index: number,
    panel?: VizPanel
  ): { cell: NotebookCellItem; index: number } | undefined {
    const clampedIndex = Math.max(0, Math.min(index, this.state.cells.length));

    if (type === 'visualization') {
      const cell = new NotebookCellItem({
        elementName: this.nextElementName(type),
        source: 'user',
        body: panel ?? this.buildVisualizationPanel(),
      });
      return { cell, index: clampedIndex };
    }

    const content = contentForBlockType(type);
    if (!content) {
      return undefined;
    }

    const cell = new NotebookCellItem({
      // A fresh name for the same reason duplicateCell needs one: serialize() writes it as the key into
      // the notebook's `elements` map, so reusing one would collapse the two cells into one element.
      elementName: this.nextElementName(type),
      // Everything the add-block menu inserts was asked for by a person, not proposed by the assistant.
      source: 'user',
      content,
    });

    return { cell, index: clampedIndex };
  }

  /** Keeps an insert before the trailing empty slot so it isn't stranded when the invariant appends a new one. */
  private clampBeforeTrailingSlot(index: number): number {
    const trailing = this.state.cells.at(-1);
    if (index >= this.state.cells.length && trailing && isEmptyMarkdown(trailing.state.content)) {
      return this.state.cells.length - 1;
    }
    return index;
  }

  /**
   * Inserts a new cell at `index`, the position the add-block button was offering.
   *
   * Returns the new cell so the caller can hand it the caret; undefined when nothing was inserted.
   */
  public addCell = (
    type: NotebookBlockType,
    index: number,
    via?: NotebookBlockInsertVia
  ): NotebookCellItem | undefined => {
    // Not convertCell: it skips undo for Paragraph and records Heading/Code as "Edit block".
    index = this.clampBeforeTrailingSlot(index);

    const built = this.buildCellFor(type, index);
    if (!built) {
      return undefined;
    }

    this.executeEdit({
      label: t('notebooks.history.add-block', 'Add block'),
      kind: NOTEBOOK_EDIT_KIND.ADD_CELL,
      perform: () => this.insertCell(built.cell, built.index),
      undo: () => this.removeCellInstance(built.cell),
    });

    if (via) {
      this.reportBlockInserted(type, via);
    }

    return built.cell;
  };

  /** "+" → "New from Saved Queries". Only called once a query is picked, so cancelling leaves nothing to undo. */
  public addCellFromSavedQuery = async (
    index: number,
    query: DataQuery,
    title?: string,
    via?: NotebookBlockInsertVia
  ): Promise<NotebookCellItem | undefined> => {
    const panel = await this.buildSavedQueryPanel(query, title);

    // Clamped only now: the cells list may have changed while the suggestion was being looked up.
    index = this.clampBeforeTrailingSlot(index);
    const built = this.buildCellFor('visualization', index, panel);
    if (!built) {
      return undefined;
    }

    this.executeEdit({
      label: t('notebooks.history.add-block', 'Add block'),
      kind: NOTEBOOK_EDIT_KIND.ADD_CELL,
      perform: () => this.insertCell(built.cell, built.index),
      undo: () => this.removeCellInstance(built.cell),
    });

    if (via) {
      this.reportBlockInserted('visualization', via);
    }

    return built.cell;
  };

  /** "/" menu counterpart of addCellFromSavedQuery: converts `cell` in place. */
  public convertCellFromSavedQuery = async (
    cell: NotebookCellItem,
    query: DataQuery,
    title?: string,
    via?: NotebookBlockInsertVia
  ): Promise<void> => {
    const panel = await this.buildSavedQueryPanel(query, title);
    // Deleted (or undone away) while the suggestion was being looked up.
    if (!this.state.cells.includes(cell)) {
      return;
    }
    this.convertCellToPanel(cell, panel);
    if (via) {
      this.reportBlockInserted('visualization', via);
    }
  };

  /**
   * Builds a fully configured detached panel so the pick lands as one undo step. Built only after
   * the suggestion lookup: the id generator scans the scene, so an id claimed before the await
   * could be handed out again.
   */
  private async buildSavedQueryPanel(query: DataQuery, title?: string): Promise<VizPanel> {
    // Warning, not error: the query still applies with the default viz, and a retry would add a second cell.
    const warnNoSuggestion = () =>
      appEvents.emit(AppEvents.alertWarning, [
        t('notebook.add-block.saved-query-no-suggestion', 'No visualization found'),
        t(
          'notebook.add-block.saved-query-no-suggestion-detail',
          'The query did not return enough data to suggest a visualization type.'
        ),
      ]);

    let suggestion: Awaited<ReturnType<typeof getVizSuggestionForQuery>>;
    try {
      const timeRange = sceneGraph.getTimeRange(this).state.value;
      suggestion = await getVizSuggestionForQuery(query, timeRange);
    } catch {
      suggestion = undefined;
    }

    const panel = this.buildVisualizationPanel();
    if (suggestion) {
      // Plain state, not changePluginType: the plugin loads (and fills in defaults) on activation.
      panel.setState({
        pluginId: suggestion.pluginId,
        options: suggestion.options ?? {},
        fieldConfig: suggestion.fieldConfig ?? { defaults: {}, overrides: [] },
      });
    } else {
      warnNoSuggestion();
    }

    if (title) {
      panel.setState({ title, hoverHeader: false });
    }

    // Straight to the runner: applyQueries would record its own undo step. Runs on activation.
    const runner = getQueryRunnerFor(panel);
    if (runner) {
      setQueryRunnerQueries(runner, [{ ...query, refId: query.refId || 'A' }]);
    }

    return panel;
  }

  /**
   * The "always one more empty block ready" invariant's own way of appending a cell (see
   * setCellContent and the renderer's own bootstrap effect) — bypasses addCell's undo/redo recording
   * entirely, on purpose: this never runs from a reader-initiated action, so it must not show up as
   * something a reader can "undo" (nor sit on the same step as whatever edit triggered it).
   */
  public appendSystemCell(index: number): NotebookCellItem | undefined {
    const built = this.buildCellFor('paragraph', index);
    if (!built) {
      return undefined;
    }

    this.insertCell(built.cell, built.index);
    return built.cell;
  }

  /**
   * Inserts a copy of a cell directly below it.
   *
   * The copy needs a fresh element name, not the original's: serialize() writes those names as the keys
   * of the notebook's `elements` map, so two cells sharing one would collapse into a single element on
   * the next round-trip — the duplicate would silently become an alias rather than a copy. A panel cell
   * also needs a fresh panel key, for the same reasons duplicate() rekeys. Narrative content is cloned
   * rather than reused, so editing the copy cannot change the original.
   */
  public duplicateCell(cell: NotebookCellItem, via?: NotebookBlockInsertVia): void {
    const index = this.state.cells.indexOf(cell);
    if (index === -1) {
      return;
    }

    const nextId = dashboardSceneGraph.getPanelIdGenerator(this);
    const copy = cell.clone({
      key: undefined,
      // A copy is a new cell, so it must not share the original's identity.
      id: undefined,
      // From the block type, not the source's name: a copy of a copy would otherwise grow the name.
      elementName: this.nextElementName(blockTypeOf(cell)),
      body: cell.state.body?.clone({
        key: getVizPanelKeyForPanelId(nextId()),
      }),
      ...(cell.state.content ? { content: structuredClone(cell.state.content) } : {}),
      // A bare .clone() would reuse the same $timeRange instance across both cells.
      ...(cell.state.$timeRange ? { $timeRange: cell.state.$timeRange.clone({ key: undefined }) } : {}),
    });

    this.executeEdit({
      label: t('notebooks.history.duplicate-block', 'Duplicate block'),
      kind: NOTEBOOK_EDIT_KIND.ADD_CELL,
      perform: () => this.insertCell(copy, index + 1),
      undo: () => this.removeCellInstance(copy),
    });

    if (via) {
      this.reportBlockInserted(blockTypeOf(cell), via);
    }
  }

  /**
   * Inserts a brand-new cell directly below `target`, with explicit content rather than a clone of an
   * existing one — Enter's own "split into a new block" gesture (see NotebookLayoutManagerRenderer's
   * onAdvance): the reader's cursor sits inside `target`, so the new block belongs immediately after
   * it, not wherever the document's own trailing empty cell happens to be. Defaults to an empty
   * paragraph when no content is given.
   *
   * Returns the new cell so the caller can hand it the caret; undefined when `target` isn't (or is no
   * longer) part of this notebook.
   */
  public insertCellAfter(target: NotebookCellItem, content?: CellContentKind): NotebookCellItem | undefined {
    const index = this.state.cells.indexOf(target);
    if (index === -1) {
      return undefined;
    }

    const cell = new NotebookCellItem({
      elementName: this.nextElementName('paragraph'),
      source: 'user',
      content: content ?? defaultMarkdownCellContentKind(),
    });

    this.executeEdit({
      label: t('notebooks.history.split-block', 'Split block'),
      kind: NOTEBOOK_EDIT_KIND.ADD_CELL,
      perform: () => this.insertCell(cell, index + 1),
      undo: () => this.removeCellInstance(cell),
    });

    return cell;
  }

  /**
   * Appends cells built outside the notebook, such as content added from another surface, as one
   * undoable step. They go above the trailing empty block, which stays the typeable slot at the end.
   * Returns the index the first one landed on.
   */
  public appendCells(cells: NotebookCellItem[], label: string): number {
    const last = this.state.cells.at(-1);
    const index = last && isEmptyMarkdown(last.state.content) ? this.state.cells.length - 1 : this.state.cells.length;

    this.executeEdit({
      label,
      kind: NOTEBOOK_EDIT_KIND.ADD_CELL,
      perform: () => {
        const next = this.state.cells.filter((cell) => !cells.includes(cell));
        next.splice(Math.min(index, next.length), 0, ...cells);
        this.setState({ cells: next });
      },
      undo: () => this.setState({ cells: this.state.cells.filter((cell) => !cells.includes(cell)) }),
    });

    return index;
  }

  public removeCell(cell: NotebookCellItem): void {
    const index = this.state.cells.indexOf(cell);
    if (index === -1) {
      return;
    }

    this.executeEdit({
      label: t('notebooks.history.delete-block', 'Delete block'),
      kind: NOTEBOOK_EDIT_KIND.REMOVE_CELL,
      perform: () => this.removeCellInstance(cell),
      undo: () => this.insertCell(cell, index),
    });
  }

  private executeEdit(action: NotebookEditAction): void {
    this.commitPendingEdits();
    // The title's own pending edit lives on the parent scene, not here.
    this.notebookScene?.commitTitleEdit();
    const history = this.editHistory;
    if (history) {
      history.execute(action);
    } else {
      action.perform();
    }
  }

  // Flushes both coalescing edit kinds before a discrete action starts, so neither is left sitting
  // underneath it on the undo stack, still open.
  public commitPendingEdits(): void {
    this.commitContentEdits();
    this.commitQueriesEdits();
    this.commitPanelTitleEdit();
  }

  private insertCell(cell: NotebookCellItem, index: number): void {
    if (this.state.cells.includes(cell)) {
      return;
    }

    cell.setPanelTitleEditing(Boolean(this.state.isEditing));
    if (this.state.isEditing) {
      cell.state.body?.setState({ hoverHeader: false });
    }

    const cells = [...this.state.cells];
    cells.splice(index, 0, cell);
    this.setState({ cells });
  }

  private removeCellInstance(cell: NotebookCellItem): void {
    const cells = this.state.cells.filter((candidate) => candidate !== cell);
    if (cells.length !== this.state.cells.length) {
      this.setState({ cells });
    }
  }

  private moveCellTo(cell: NotebookCellItem, toIndex: number): void {
    const fromIndex = this.state.cells.indexOf(cell);
    if (fromIndex === -1 || fromIndex === toIndex) {
      return;
    }

    const cells = [...this.state.cells];
    cells.splice(fromIndex, 1);
    cells.splice(toIndex, 0, cell);
    this.setState({ cells });
  }

  /** `${base}-${random}`, retried until no cell has it. */
  private nextElementName(base: string): string {
    const taken = new Set(this.state.cells.map((current) => current.state.elementName));

    return mintElementName(base, (name) => taken.has(name));
  }

  public addPanel(): void {}

  public cloneLayout(): NotebookLayoutManager {
    return this.clone({});
  }

  // Same as the dashboard layout managers: a plain clone would reuse the originals' panel-<id> keys,
  // which collide in findVizPanelByKey and in the panelId enrichDataRequest feeds to query caching.
  public duplicate(panelIdGenerator?: PanelIdGenerator): NotebookLayoutManager {
    const nextId = panelIdGenerator ?? dashboardSceneGraph.getPanelIdGenerator(this);

    const cells = this.state.cells.map((cell) =>
      cell.clone({
        key: undefined,
        // A copy of the layout is a copy of its cells, which are new cells with ids of their own.
        id: undefined,
        body: cell.state.body?.clone({ key: getVizPanelKeyForPanelId(nextId()) }),
        ...(cell.state.content ? { content: structuredClone(cell.state.content) } : {}),
        ...(cell.state.$timeRange ? { $timeRange: cell.state.$timeRange.clone({ key: undefined }) } : {}),
      })
    );

    return this.clone({ key: undefined, cells });
  }

  public getOutlineChildren(): SceneObject[] {
    return [];
  }

  public getAllGridTypes(): string[] {
    return [];
  }

  public static createFromLayout(): NotebookLayoutManager {
    return new NotebookLayoutManager({ cells: [] });
  }
}

function snapshotVisualization(panel: VizPanel) {
  return {
    pluginId: panel.state.pluginId,
    options: structuredClone(panel.state.options),
    fieldConfig: structuredClone(panel.state.fieldConfig),
  };
}

async function applyVisualizations(panels: VizPanel[], snapshots: Array<ReturnType<typeof snapshotVisualization>>) {
  const results = await Promise.allSettled(
    panels.map(async (panel, index) => {
      const snapshot = snapshots[index];
      if (isEqual(snapshotVisualization(panel), snapshot)) {
        return;
      }
      await panel.changePluginType(
        snapshot.pluginId,
        structuredClone(snapshot.options),
        structuredClone(snapshot.fieldConfig)
      );
      panel.onOptionsChange(structuredClone(snapshot.options), true);
      panel.onFieldConfigChange(structuredClone(snapshot.fieldConfig), true);
    })
  );
  const failure = results.find((result) => result.status === 'rejected');
  if (failure) {
    throw failure.reason;
  }
}

function NotebookLayoutManagerRenderer({ model }: SceneComponentProps<NotebookLayoutManager>) {
  const styles = useStyles2(getStyles);
  const { cells, title, tags, isEditing, showTimeRange, key } = model.useState();
  const { openDrawer } = useQueryLibraryContext();
  const sidebar = useNotebookSidebar();
  const hiddenBySection = sidebar?.foldable ? cellsHiddenBySection(cells, sidebar.isOpen) : undefined;
  const isEmptyNotebook = cells.every((cell) => !cell.state.body && isEmptyMarkdown(cell.state.content));
  // The sidebar shows its empty state while every block is empty, until you pick Heading, Text or
  // Code block from it here. Then the (still empty) blocks show so you can type.
  const [startedWritingIn, setStartedWritingIn] = useState<string | undefined>();
  const sidebarEmpty = Boolean(sidebar) && isEmptyNotebook && startedWritingIn !== key;

  const sceneTimeRange = sceneGraph.getTimeRange(model);
  const { value: timeRange } = sceneTimeRange.useState();

  const onTagsChange = useCallback((nextTags: string[]) => model.setTagsFromHeader(nextTags), [model]);
  const onTitleChange = useCallback((nextTitle: string) => model.setTitleFromHeader(nextTitle), [model]);

  // Only the drop position lives in React state; the reorder itself lives on the model. onDragUpdate
  // fires when the drop index changes, not on every pointer move, so this re-renders the list a
  // handful of times per drag.
  const [drag, setDrag] = useState<NotebookDragState | null>(null);

  const [focusRequest, setFocusRequest] = useState<{
    key: string;
    id: number;
    caretOffset?: number;
    scrollAlign?: ScrollLogicalPosition;
  } | null>(null);
  const nextFocusId = useRef(0);

  const requestFocus = useCallback(
    (key: string | null | undefined, caretOffset?: number, scrollAlign?: ScrollLogicalPosition) => {
      if (!key) {
        setFocusRequest(null);
        return;
      }
      nextFocusId.current += 1;
      setFocusRequest({ key, id: nextFocusId.current, caretOffset, scrollAlign });
    },
    []
  );

  useEffect(() => {
    if (!isEditing) {
      return;
    }
    if (cells.length === 0) {
      requestFocus(model.appendSystemCell(0)?.state.key);
      return;
    }
    const last = cells[cells.length - 1];
    if (!isEmptyMarkdown(last.state.content)) {
      model.appendSystemCell(cells.length);
    }
  }, [isEditing, cells, model, requestFocus]);

  const onAdd = useCallback(
    (type: NotebookBlockType, index: number, via: NotebookBlockInsertVia) => {
      // The reader asked for a block, so the caret belongs in it rather than one click away.
      requestFocus(model.addCell(type, index, via)?.state.key);
    },
    [model, requestFocus]
  );

  // Nothing is inserted until onSelectQuery fires — cancelling the drawer leaves the notebook untouched.
  const onAddSavedQuery = useCallback(
    (index: number, via: NotebookBlockInsertVia = NOTEBOOK_BLOCK_INSERT_VIA.PLUS_MENU) => {
      openDrawer({
        onSelectQuery: async (query, title) => {
          const cell = await model.addCellFromSavedQuery(index, query, title, via);
          requestFocus(cell?.state.key);
        },
        options: { context: CoreApp.Notebook },
      });
    },
    [model, openDrawer, requestFocus]
  );

  // ArrowUp/ArrowDown once the caret (or, for a Panel/Collapsed cell, the frame itself — see
  // NotebookCellFrame) has nowhere further to go within the current cell. No wraparound at the
  // first/last cell, matching every other block editor.
  const onNavigate = useCallback(
    (fromIndex: number, direction: 'up' | 'down') => {
      const target = cells[direction === 'up' ? fromIndex - 1 : fromIndex + 1];
      if (!target) {
        return;
      }
      requestFocus(target.state.key, direction === 'down' ? 0 : undefined, direction === 'down' ? 'start' : 'end');
    },
    [cells, requestFocus]
  );

  // Backspace in an empty cell removes it and hands the caret to the cell it leaves behind, as in any
  // other block editor. With no cell above, the next one takes the caret instead; with no neighbour at
  // all there is nothing to hand off to, so the last empty cell stays as the document's typeable slot.
  // When the cursor is already in the trailing empty markdown slot, just move the caret up without
  // deleting and re-creating it (which would push a spurious "Delete block" entry onto undo history).
  const onBackspace = useCallback(
    (index: number) => {
      const cell = cells[index];
      const previous = cells[index - 1];
      const next = cells[index + 1];
      const target = previous ?? next;
      if (!cell || !target) {
        return;
      }

      if (index === cells.length - 1 && isEmptyMarkdown(cell.state.content)) {
        requestFocus(target.state.key);
        return;
      }

      confirmRemoveCell(model, cell);
      // A non-discardable cell opened the confirmation instead of being removed; moving the caret
      // while the modal is up would leave it somewhere the reader did not ask for.
      if (!isDiscardableContent(cell.state.content)) {
        return;
      }
      requestFocus(target.state.key, previous ? undefined : 0, previous ? undefined : 'start');
    },
    [cells, model, requestFocus]
  );

  const onDragStart = useCallback((start: DragStart) => {
    setDrag({ source: start.source.index, destination: start.source.index });
  }, []);

  const onDragUpdate = useCallback((update: DragUpdate) => {
    setDrag({ source: update.source.index, destination: update.destination?.index ?? null });
  }, []);

  const onDragEnd = useCallback(
    (result: DropResult) => {
      setDrag(null);

      // Dropped outside the list, or back where it started.
      if (!result.destination || result.destination.index === result.source.index) {
        return;
      }

      model.moveCell(result.source.index, result.destination.index);
    },
    [model]
  );

  return (
    <div
      className={cx(
        NOTEBOOK_DOCUMENT_CLASS,
        styles.document,
        sidebar && (sidebar.foldable ? styles.documentSidebarNarrow : styles.documentSidebarWide)
      )}
    >
      <header
        className={cx(styles.header, sidebar && styles.headerSidebar, sidebar?.foldable && styles.headerSidebarNarrow)}
      >
        <NotebookDocumentHeader
          titleVariant={sidebar ? 'h3' : 'h1'}
          titleAccessory={sidebar?.titleAccessory}
          belowTitle={sidebar?.belowTitle}
          title={title}
          tags={tags}
          timeRange={showTimeRange ? timeRange : undefined}
          timeZone={sceneTimeRange.getTimeZone()}
          isEditing={isEditing}
          onTagsChange={onTagsChange}
          onTitleChange={onTitleChange}
        />
      </header>

      {sidebarEmpty && (
        <div className={styles.emptySidebar}>
          <Stack direction="column" alignItems="center" gap={1}>
            <div className={styles.emptyIcon}>
              <Icon name="book" />
            </div>
            <Text element="h4" variant="h5">
              <Trans i18nKey="notebook.sidebar.empty-title">Nothing here yet</Trans>
            </Text>
            <Text element="p" color="secondary" textAlignment="center">
              <Trans i18nKey="notebook.sidebar.empty-help-folds">
                Use <strong>Add to notebook</strong> on any dashboard panel or Explore result, or write a note below.
                Everything folds into rows you can open in place.
              </Trans>
            </Text>
            {isEditing && (
              <NotebookFooterAddCell
                hideVisualization
                showDivider={false}
                sidebarLabels
                onAdd={(type) => {
                  setStartedWritingIn(key);
                  onAdd(type, cells.length, NOTEBOOK_BLOCK_INSERT_VIA.FOOTER);
                }}
                onAddSavedQuery={() => {
                  setStartedWritingIn(key);
                  onAddSavedQuery(cells.length, NOTEBOOK_BLOCK_INSERT_VIA.FOOTER);
                }}
              />
            )}
          </Stack>
        </div>
      )}

      <div className={styles.column}>
        <DragDropContext onDragStart={onDragStart} onDragUpdate={onDragUpdate} onDragEnd={onDragEnd}>
          <Droppable droppableId={key!} direction="vertical">
            {(dropProvided) => (
              <div
                className={cx(styles.list, isEditing && styles.listEditing)}
                ref={dropProvided.innerRef}
                {...dropProvided.droppableProps}
              >
                {cells.map((cell, index) => (
                  <NotebookCellFrame
                    key={cell.state.key}
                    cell={cell}
                    index={index}
                    isEditing={isEditing}
                    autoFocus={cell.state.key === focusRequest?.key}
                    focusRequestId={focusRequest && cell.state.key === focusRequest.key ? focusRequest.id : undefined}
                    caretOffset={
                      focusRequest && cell.state.key === focusRequest.key ? focusRequest.caretOffset : undefined
                    }
                    scrollAlign={
                      focusRequest && cell.state.key === focusRequest.key ? focusRequest.scrollAlign : undefined
                    }
                    // An empty sidebar notebook shows the empty state instead of a blank line to type on.
                    hidden={sidebarEmpty || Boolean(cell.state.key && hiddenBySection?.has(cell.state.key))}
                    isDragActive={drag !== null}
                    dropIndicator={getCellDropIndicator(drag, index)}
                    onAdd={(type, cellIndex) => onAdd(type, cellIndex, NOTEBOOK_BLOCK_INSERT_VIA.PLUS_MENU)}
                    onAddSavedQuery={onAddSavedQuery}
                    onDuplicate={() => model.duplicateCell(cell, NOTEBOOK_BLOCK_INSERT_VIA.DUPLICATE)}
                    onDelete={() => confirmRemoveCell(model, cell)}
                    onAdvance={(remainder, marker) => {
                      // With neither a marker nor a remainder, insertCellAfter's own empty-paragraph
                      // default applies — see splitSeed for how the two combine otherwise.
                      const { text, caretOffset } = splitSeed(remainder, marker);
                      const created = model.insertCellAfter(
                        cell,
                        text !== undefined ? { kind: 'Markdown', spec: { text } } : undefined
                      );
                      // The split point, not the end of whatever text got carried along with it — see
                      // requestFocus's own doc comment on `caretOffset`.
                      requestFocus(created?.state.key, caretOffset);
                    }}
                    onFocusRequest={() => requestFocus(cell.state.key)}
                    // Undefined outside edit mode, same as every other cell control here. A read-only
                    // Code cell still mounts a (readOnly) CodeMirror instance, so without this its own
                    // ArrowUp/Down keymap would happily fire while just reading the notebook.
                    onNavigate={isEditing ? (direction) => onNavigate(index, direction) : undefined}
                    onBackspace={isEditing ? () => onBackspace(index) : undefined}
                  />
                ))}
                {dropProvided.placeholder}
              </div>
            )}
          </Droppable>
        </DragDropContext>

        {isEditing && !sidebarEmpty && (
          <NotebookFooterAddCell
            // No room for a chart to be built in the narrow sidebar; add panels from a dashboard instead.
            hideVisualization={sidebar?.foldable}
            // Same names as the sidebar's empty state.
            sidebarLabels={Boolean(sidebar)}
            onAdd={(type) => onAdd(type, cells.length, NOTEBOOK_BLOCK_INSERT_VIA.FOOTER)}
            onAddSavedQuery={() => onAddSavedQuery(cells.length, NOTEBOOK_BLOCK_INSERT_VIA.FOOTER)}
          />
        )}
      </div>
    </div>
  );
}

/**
 * The content a freshly added or converted block starts with. Heading and paragraph are both markdown
 * cells — the menu offers them as separate entries because that is how a reader thinks about what
 * they're adding, but the editor underneath is the same one. A heading starts with its marker already
 * typed so the live-preview cell opens straight into "type your heading text" rather than a blank
 * block the reader has to know to prefix themselves.
 *
 * Visualization isn't handled here — it builds a `body` (a Panel VizPanel), not `content`. See
 * buildCellFor and convertCellToPanel; both intercept it before ever reaching this function, so the
 * case below is unreachable in practice — kept for the switch's own exhaustiveness.
 */
function contentForBlockType(type: NotebookBlockType): CellContentKind | undefined {
  switch (type) {
    case 'heading':
      return { kind: 'Markdown', spec: { text: '# ' } };
    case 'paragraph':
      return defaultMarkdownCellContentKind();
    case 'code':
      return defaultCodeCellContentKind();
    case 'visualization':
      return undefined;
  }
}

/**
 * What Enter's split-off cell (see NotebookLayoutManagerRenderer's onAdvance) should start with, and
 * where its caret belongs. `remainder` is every line MarkdownCell found after the caret, exactly as
 * the reader left it — which, for a cell that already holds further list items typed in via
 * Shift+Enter, includes those items too, each already carrying its own marker. `marker` only ever
 * describes the item the caret was actually in, so it only belongs in front of *that* item's leftover
 * text: once the caret sat at the very end of it, gluing the marker onto the whole remainder instead
 * would prefix an extra, empty item ahead of the next one rather than cleanly handing it over.
 */
export function splitSeed(
  remainder: string,
  marker: string | undefined
): { text: string | undefined; caretOffset: number } {
  if (marker === undefined) {
    return { text: remainder || undefined, caretOffset: 0 };
  }

  const newlineIndex = remainder.indexOf('\n');
  const restOfCaretLine = newlineIndex === -1 ? remainder : remainder.slice(0, newlineIndex);
  const laterLines = newlineIndex === -1 ? '' : remainder.slice(newlineIndex + 1);

  if (restOfCaretLine === '' && laterLines) {
    return { text: laterLines, caretOffset: 0 };
  }

  return { text: marker + remainder, caretOffset: marker.length };
}

function confirmRemoveCell(model: NotebookLayoutManager, cell: NotebookCellItem) {
  // Nothing to lose, nothing to confirm — see isDiscardableContent for what that means per block type.
  if (isDiscardableContent(cell.state.content)) {
    model.removeCell(cell);
    return;
  }

  appEvents.publish(
    new ShowConfirmModalEvent({
      title: t('notebook.cell.delete-confirm-title', 'Delete block?'),
      text: t(
        'notebook.cell.delete-confirm-text',
        'This removes the block and its content from the notebook. Are you sure you want to continue?'
      ),
      yesText: t('notebook.cell.delete-confirm-yes', 'Delete'),
      onConfirm: () => model.removeCell(cell),
    })
  );
}

const getStyles = (theme: GrafanaTheme2) => ({
  document: css({
    maxWidth: 900,
    margin: '0 auto',
    padding: theme.spacing(3, 4, 6, 8),
    [theme.breakpoints.up('md')]: {
      paddingLeft: theme.spacing(11),
      paddingRight: theme.spacing(7),
    },
    width: '100%',
  }),
  header: css({
    marginBottom: theme.spacing(3),
    paddingBottom: theme.spacing(2),
    borderBottom: `1px solid ${theme.colors.border.weak}`,
  }),
  // The sidebar sizes to itself, not the window, so the page's viewport padding does not apply.
  documentSidebarNarrow: css({
    maxWidth: 'none',
    padding: theme.spacing(1, 1, 4, 1),
    [theme.breakpoints.up('md')]: {
      paddingLeft: theme.spacing(1),
      paddingRight: theme.spacing(1),
    },
  }),
  documentSidebarWide: css({
    maxWidth: 'none',
    padding: theme.spacing(1, 3, 4, 10),
    [theme.breakpoints.up('md')]: {
      paddingLeft: theme.spacing(10),
      paddingRight: theme.spacing(3),
    },
  }),
  // The editor's lines start 6px in (CodeMirror's own line padding), so the title and tags start there too
  // to sit on the same left edge as the text below them.
  headerSidebar: css({
    marginBottom: theme.spacing(2),
    paddingBottom: theme.spacing(1),
    paddingLeft: theme.spacing(0.75),
    borderBottom: 'none',
  }),
  // Narrow blocks also leave room on the left for their drag handle.
  headerSidebarNarrow: css({
    paddingTop: theme.spacing(1),
    paddingLeft: theme.spacing(3.75),
    paddingRight: theme.spacing(1),
  }),
  // Centred in the sidebar's height, under the title, as in the scratchpad design.
  emptySidebar: css({
    display: 'flex',
    flexDirection: 'column',
    justifyContent: 'center',
    minHeight: '55vh',
    maxWidth: 360,
    margin: '0 auto',
    padding: theme.spacing(0, 2),
  }),
  emptyIcon: css({
    display: 'flex',
    alignItems: 'center',
    justifyContent: 'center',
    width: theme.spacing(4),
    height: theme.spacing(4),
    border: `1px solid ${theme.colors.border.weak}`,
    borderRadius: theme.shape.radius.default,
    background: theme.colors.background.secondary,
    color: theme.colors.text.secondary,
  }),
  // Wraps the droppable cell list and the footer add-row; the per-cell rhythm belongs to the list.
  column: css({
    display: 'flex',
    flexDirection: 'column',
    width: '100%',
  }),
  list: css({
    display: 'flex',
    flexDirection: 'column',
    gap: theme.spacing(1),
    width: '100%',
  }),
  listEditing: css({
    gap: 0,
    // Without this, the cell you type in and the cell under the pointer both show their controls. So
    // the pointer wins: this hides the controls on every cell the pointer is not over. Whatever holds
    // focus stays visible, because a tab stop at opacity 0 is a focus trap. A control that pinned
    // itself stays too, which is how a control with an open menu keeps the menu anchored.
    '@media (hover: hover)': {
      [`&:has(.${NOTEBOOK_CELL_FRAME_CLASS}:hover) .${NOTEBOOK_CELL_FRAME_CLASS}:not(:hover) > .${NOTEBOOK_CELL_CONTROLS_CLASS}:not(:focus-within):not(.${NOTEBOOK_CELL_CONTROLS_PINNED_CLASS})`]:
        {
          opacity: 0,
          pointerEvents: 'none',
        },
    },
  }),
});

/**
 * The block a cell comes to when it is duplicated. A markdown cell is a heading when it opens with
 * heading syntax and a paragraph otherwise, which is how the menu's two text blocks are told apart.
 */
function blockTypeOf(cell: NotebookCellItem): NotebookBlockType {
  const { body, content } = cell.state;
  if (body) {
    return 'visualization';
  }
  if (content?.kind === 'Code') {
    return 'code';
  }

  return content?.kind === 'Markdown' && /^\s{0,3}#{1,6}\s/.test(content.spec.text) ? 'heading' : 'paragraph';
}
