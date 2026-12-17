import { isEqual, isUndefined, omitBy } from 'lodash';

import { t } from '@grafana/i18n';
import { getPanelPluginMetasMap } from '@grafana/runtime/internal';
import { sceneUtils } from '@grafana/scenes';
import { buildSceneTimeRange } from 'app/features/dashboard-scene/serialization/shared/timeSettings';

import { NOTEBOOK_EDIT_SESSION_SOURCE } from '../analytics/types';
import { notebookResourceFor } from '../api/notebookResource';
import { NOTEBOOK_EDIT_KIND } from '../scene/NotebookEditHistory';
import { type NotebookScene, type NotebookSceneState } from '../scene/NotebookScene';
import { isEmptyMarkdown } from '../scene/layout-notebook/cellEmptiness';
import { validateNotebookSpec } from '../schema/notebookSpecSchema';
import { type Spec as NotebookSpec } from '../types';

const UNKNOWN_SURVIVORS_WARNING =
  'The notebook could not be checked after the write, so it is unknown which cells survived it.';

export interface ApplyNotebookSpecOptions<Refusal> {
  /** Validate the spec against the notebook schema first, and refuse it when invalid. */
  validate: boolean;
  /**
   * What to do with panel looks the person reading changed and nobody has decided about. Without it, a
   * notebook with such changes is refused untouched, so the caller can ask first.
   */
  viewOnlyChanges?: 'keep' | 'discard';
  /**
   * The caller already refused a notebook with unresolved view-only changes, before awaiting anything of
   * its own (the mutation API checks before its conflict read), so they are not checked again here.
   */
  viewOnlyChangesChecked?: boolean;
  /**
   * Checked synchronously after everything awaited, immediately before the swap: nothing can change the
   * notebook between it and the write. A refusal leaves the notebook untouched.
   */
  gate?: () => Refusal | undefined;
  /**
   * Whether the write starts a normal edit session, as the mutation API's writes do. Composer owns
   * its mode and holds its writes back from saving until the session ends.
   */
  enterEditMode: boolean;
}

export type ApplyNotebookSpecResult<Refusal> =
  | { status: 'applied'; changed: boolean; spec?: NotebookSpec; warnings: string[] }
  /** Panel looks a reader changed and the caller did not resolve. */
  | { status: 'view_only_changes'; elements: string[] }
  | { status: 'invalid'; error: string }
  | { status: 'refused'; refusal: Refusal };

/**
 * Replaces the notebook with `rawSpec`, as one step on its edit history (native undo reverts it whole).
 * Saving is the caller's: the mutation API saves at once, Composer when its session ends.
 *
 * Three phases, so a caller can check the notebook it is about to overwrite at the last moment:
 * 1. prepare: validate, resolve view-only changes and rebuild the scene from the spec, awaiting what it must;
 * 2. gate: the caller's `gate`, synchronously, with nothing awaited after it;
 * 3. swap: the new scene state goes in through the edit history.
 */
export async function applyNotebookSpec<Refusal = never>(
  scene: NotebookScene,
  rawSpec: unknown,
  { validate, viewOnlyChanges, viewOnlyChangesChecked = false, gate, enterEditMode }: ApplyNotebookSpecOptions<Refusal>
): Promise<ApplyNotebookSpecResult<Refusal>> {
  // 1. Prepare. Checked first and before anything else touches the scene: a caller that has not yet asked
  // the person reading what to do with their changes gets nothing done, rather than a half-applied write it
  // would then have to explain.
  const pendingViewOnlyChanges = viewOnlyChangesChecked ? [] : scene.autosave.viewOnlyVizChanges();
  if (pendingViewOnlyChanges.length > 0 && !viewOnlyChanges) {
    return { status: 'view_only_changes', elements: pendingViewOnlyChanges };
  }

  const warnings: string[] = [];
  let notebookSpec: NotebookSpec;
  if (validate) {
    const result = validateNotebookSpec(rawSpec);
    if (!result.success || !result.data) {
      return { status: 'invalid', error: `Validation failed: ${result.errors.join(', ')}` };
    }
    warnings.push(...result.warnings);
    notebookSpec = result.data;
  } else {
    // eslint-disable-next-line @typescript-eslint/consistent-type-assertions -- unvalidated path: caller-supplied spec is checked by the transform
    notebookSpec = rawSpec as NotebookSpec;
  }

  if (enterEditMode && viewOnlyChanges) {
    notebookSpec = mergeReaderPanelConfigs(notebookSpec, scene.autosave.resolveViewOnlyVizChanges(viewOnlyChanges));
  }

  // Both are loaded before the scene changes, so a failed import cannot leave it changed but unsaved.
  const [{ transformNotebookToScene }, { buildNotebookTimeSettings, transformNotebookSceneToSaveModel }] =
    await Promise.all([
      import(/* webpackChunkName: "notebook-serialization" */ '../serialization/transformNotebookToScene'),
      import(/* webpackChunkName: "notebook-serialization" */ '../serialization/transformNotebookSceneToSaveModel'),
    ]);

  // Panel cells in the incoming spec are built synchronously by the transform below.
  await getPanelPluginMetasMap();

  // 2. Gate, synchronously: nothing below this line awaits, so nothing can run between the checks and the
  // write.
  const refusal = gate?.();
  if (refusal !== undefined) {
    return { status: 'refused', refusal };
  }

  const previousSpec = enterEditMode ? undefined : scene.autosave.readSpecForComposer();
  if (previousSpec && viewOnlyChanges === 'discard') {
    notebookSpec = mergeReaderPanelConfigs(
      notebookSpec,
      scene.autosave.resolveViewOnlyVizChanges('keep'),
      previousSpec,
      'discard'
    );
  }
  let rebuilt = transformNotebookToScene(notebookResourceFor(scene.state.uid, notebookSpec));
  let nextSpec = previousSpec && transformNotebookSceneToSaveModel(rebuilt);
  if (previousSpec && nextSpec) {
    const sameTime = isEqual(
      omitBy(nextSpec.timeSettings, isUndefined),
      omitBy(previousSpec.timeSettings, isUndefined)
    );
    const sameDocument = isEqual(
      JSON.parse(JSON.stringify({ ...nextSpec, timeSettings: previousSpec.timeSettings })),
      JSON.parse(JSON.stringify(previousSpec))
    );
    if (sameTime && sameDocument) {
      return { status: 'applied', changed: false, spec: previousSpec, warnings };
    }
    if (viewOnlyChanges === 'keep') {
      const withReaderConfigs = mergeReaderPanelConfigs(
        nextSpec,
        scene.autosave.resolveViewOnlyVizChanges('keep'),
        previousSpec
      );
      if (withReaderConfigs !== nextSpec) {
        rebuilt = transformNotebookToScene(notebookResourceFor(scene.state.uid, withReaderConfigs));
        nextSpec = transformNotebookSceneToSaveModel(rebuilt);
      }
    }
    if (sameTime) {
      // A content edit must not move the reader's time picker.
      const readerTime = buildNotebookTimeSettings(scene);
      rebuilt.setState({ $timeRange: buildSceneTimeRange(readerTime) });
      rebuilt.state.refreshPicker.setState({ refresh: readerTime.autoRefresh });
    }
  }

  // 3. Swap. Only once the replacement exists: entering edit mode changes the mode and what autosave counts
  // as edited, which a spec that fails to rebuild must not leave behind.
  if (enterEditMode) {
    scene.enterEditModeForDocumentWrite(NOTEBOOK_EDIT_SESSION_SOURCE.ASSISTANT);
  }

  // Closes out any cell or title edit still coalescing, so it lands as its own undo step under this one
  // instead of being folded into (or lost under) the whole-document swap.
  scene.state.body.commitPendingEdits();
  scene.commitTitleEdit();

  const previousState = scene.state;
  const newState = {
    ...sceneUtils.cloneSceneObjectState(rebuilt.state, { key: scene.state.key }),
    overlay: undefined,
  };
  const swap = (state: NotebookSceneState, authoredSpec?: NotebookSpec) => {
    scene.setState({ ...state, ...currentMode(scene) });
    if (authoredSpec && (scene.state.isEditing || scene.state.isComposing)) {
      scene.autosave.markComposerDocumentChange(authoredSpec);
    }
  };

  scene.editHistory.execute({
    label: t('notebook.mutation-api.apply-spec.undo-label', 'Assistant edit'),
    // Known simplification: a whole-spec apply can add, remove and move several cells at once, which EDIT
    // doesn't really mean ("a cell that was already there, changed"). Attributing it correctly needs a
    // before/after cell diff to tell an actual add/remove/move apart from a cell that only shifted because a
    // neighbor was added or removed — left for a follow-up rather than done here. For now this just
    // undercounts cellsAdded/cellsRemoved/cellsMoved for an assistant-written session; editCount itself is
    // still right.
    kind: NOTEBOOK_EDIT_KIND.EDIT,
    // The mode is the scene's at the time, not the document's: undoing a Composer edit later, in edit mode,
    // must not reopen Composer or leave editing.
    perform: () => swap(newState, nextSpec),
    undo: () => swap(previousState, previousSpec),
  });

  let appliedNotebook: NotebookSpec | undefined;
  try {
    appliedNotebook = enterEditMode ? transformNotebookSceneToSaveModel(scene) : scene.autosave.readSpecForComposer();
    warnings.push(...droppedCellWarnings(notebookSpec, appliedNotebook));
  } catch {
    warnings.push(UNKNOWN_SURVIVORS_WARNING);
  }

  return { status: 'applied', changed: true, spec: appliedNotebook, warnings };
}

function mergeReaderPanelConfigs(
  spec: NotebookSpec,
  readerConfigs: ReturnType<NotebookScene['autosave']['resolveViewOnlyVizChanges']>,
  previousSpec?: NotebookSpec,
  action: 'keep' | 'discard' = 'keep'
): NotebookSpec {
  if (!readerConfigs.size) {
    return spec;
  }

  let elements: NotebookSpec['elements'] | undefined;
  for (const [name, vizConfig] of readerConfigs) {
    const element = spec.elements[name];
    const previous = previousSpec?.elements[name];
    if (element?.kind !== 'Panel') {
      continue;
    }

    const previousConfig = previous?.kind === 'Panel' ? previous.spec.vizConfig : undefined;
    const expected = action === 'keep' ? previousConfig : vizConfig;
    const replacement = action === 'keep' ? vizConfig : previousConfig;
    // Only reconcile an unchanged config. An explicit edit wins over either reader resolution.
    if (replacement && (!previousSpec || isEqual(element.spec.vizConfig, expected))) {
      elements ??= { ...spec.elements };
      elements[name] = { ...element, spec: { ...element.spec, vizConfig: replacement } };
    }
  }
  return elements ? { ...spec, elements } : spec;
}

function currentMode(scene: NotebookScene) {
  const { uid, isEditing, isComposing, composerEditing } = scene.state;
  return { uid, isEditing, isComposing, composerEditing };
}

function droppedCellWarnings(requested: NotebookSpec, applied: NotebookSpec): string[] {
  const survived = new Set(applied.layout.spec.cells.map((cell) => cell.spec.element.name));
  const dropped = [...new Set(requestedCellNames(requested))].filter((name) => !survived.has(name));

  return dropped.length > 0
    ? [`These cells were not applied and are missing from the notebook: ${dropped.join(', ')}.`]
    : [];
}

// The trailing empty block is excluded because the save model leaves it out too (see
// NotebookLayoutManager.contentCells), so counting it would report a cell as lost when none was.
// `cells` is guarded because the spec comes from the caller, and Go marshals an empty slice as null.
function requestedCellNames(spec: NotebookSpec): string[] {
  const cells = spec.layout.spec.cells ?? [];
  const last = cells[cells.length - 1];
  const lastElement = last ? spec.elements?.[last.spec.element.name] : undefined;
  const endsWithEmptyBlock = lastElement?.kind === 'Cell' && isEmptyMarkdown(lastElement.spec.content);

  return (endsWithEmptyBlock ? cells.slice(0, -1) : cells).map((cell) => cell.spec.element.name);
}
