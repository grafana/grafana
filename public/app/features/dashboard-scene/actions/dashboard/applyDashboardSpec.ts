import { isEqual, omitBy, pick } from 'lodash';

import { locationService } from '@grafana/runtime';
import {
  NewSceneObjectAddedEvent,
  sceneGraph,
  type SceneObject,
  type SceneVariable,
  sceneUtils,
  type SceneObjectUrlValue,
  type SceneObjectUrlValues,
  SceneVariableSet,
} from '@grafana/scenes';
import { type Spec as DashboardV2Spec } from '@grafana/schema/apis/dashboard.grafana.app/v2';

import { type DashboardScene } from '../../scene/DashboardScene';
import { type TabsLayoutManager } from '../../scene/layout-tabs/TabsLayoutManager';
import { buildDashboardWithAccessInfoFromScene } from '../../serialization/buildDashboardWithAccessInfoFromScene';
import { transformSaveModelSchemaV2ToScene } from '../../serialization/transformSaveModelSchemaV2ToScene';
import { transformSceneToSaveModelSchemaV2 } from '../../serialization/transformSceneToSaveModelSchemaV2';
import { getShadowedPredefinedVariables, replaceShadowedPredefinedVariables } from '../../settings/variables/utils';
import { isPredefinedOrigin } from '../../utils/predefinedVariables';
import { edit } from '../utils/edit';

// Minimal structural type for the bits of DashboardSceneUrlSync the rebuild drives, without
// importing it (avoids a circular import).
type DashboardUrlSync = {
  retainEditPanelAcrossRebuild: (panelId: string) => void;
  updateFromUrl: (values: SceneObjectUrlValues) => void;
};

export interface ApplyDashboardSpecProps {
  scene: DashboardScene;
  spec: DashboardV2Spec;
  description: string;
  /** Where the spec edit came from, reported with undo/redo interactions. */
  scope: string;
  actor?: string;
}

export function applyDashboardSpec({ scene, spec, description, scope, actor }: ApplyDashboardSpecProps): void {
  const dto = buildDashboardWithAccessInfoFromScene(scene, spec);
  const rebuilt = transformSaveModelSchemaV2ToScene(dto);
  // The URL state each spec produces on its own, before any URL is applied. Their difference is
  // what the apply changes; everything else is a view the URL keeps (tab, zoom, ad hoc edits).
  // The previous one takes a serialize and a rebuild of the whole dashboard, so it is only
  // computed once a swap finds the URL disagreeing with the incoming tree.
  const nextSpecUrl = sceneUtils.getUrlState(rebuilt);
  let previousSpecUrl: SceneObjectUrlValues | undefined;
  const getPreviousSpecUrl = () => (previousSpecUrl ??= specUrlState(scene));

  // Keep sidebar alive - otherwise undo/redo stack would be wiped out
  const { loadingView: rebuiltLoading, ...newState } = sceneUtils.cloneSceneObjectState(rebuilt.state, {
    key: scene.state.key,
    sidebar: scene.state.sidebar,
    // Template identity and what a loader sets from where the dashboard is stored are not part of the
    // dashboard spec or its access DTO, so the rebuild cannot restate them.
    meta: {
      ...rebuilt.state.meta,
      isDashboardTemplate: scene.state.meta.isDashboardTemplate,
      ...omitBy(
        pick(scene.state.meta, ['provisioned', 'provisionedExternalId', 'fromScript', 'fromFile']),
        (value) => value === undefined
      ),
    },
  });
  // A plan's building screen is still up during the build's first write; undoing that write must
  // not restore it, since nothing would be left to end it. Leaving `planning` out of the merge
  // keeps whatever is current.
  const { loadingView: previousLoading, planning: previousPlanning, ...previousState } = scene.state;

  // `setState` merges, so an open panel editor would survive the swap still driving the
  // VizPanel and layout item of the tree we just discarded: edits made through it never reach
  // the new tree, and so are absent from a save or a read. Drop it and re-open through url
  // sync, the same path `?editPanel=` takes, which resolves the id against the current tree,
  // waits for a library panel to load, and leaves the pane closed when the applied spec no
  // longer has the panel.
  const requestedPanel = scene.urlSync?.getUrlState().editPanel;
  const editPanelKey =
    scene.state.editPanel?.getUrlKey() ?? (typeof requestedPanel === 'string' ? requestedPanel : undefined);
  // eslint-disable-next-line @typescript-eslint/consistent-type-assertions -- narrow the base handler to the dashboard's own, which owns the hold below
  const urlSync = scene.urlSync as DashboardUrlSync | undefined;
  // The first perform swaps in a fresh tree, which queries on its own; a later one is a redo.
  let performed = false;
  // The refresh a perform starts rebuilds the hidden-variable stash for the spec's locals, so undo
  // puts back the stash that matches the tree it restores.
  let previousShadowed: SceneVariable[] = [];

  edit({
    meta: { actionId: 'dashboard.editSchema', scope, ...(actor ? { actor } : {}) },
    source: scene,
    description,
    perform: () => {
      if (editPanelKey) {
        // Dropping the pane below writes `?editPanel=` out of the URL, and the re-open cannot
        // always put it back in the same tick: a library panel has to load first. Hold the param
        // so a reload during that window, or a load that never completes, still names the panel.
        urlSync?.retainEditPanelAcrossRebuild(editPanelKey);
      }

      // Planned before the swap, while the outgoing tree is still the one a previous spec state
      // has to be read from. The incoming tree holds exactly `nextSpecUrl` until the re-sync.
      const urlUpdates = urlUpdatesForSwap(scene, {
        incoming: nextSpecUrl,
        outgoingKeys: Object.keys(sceneUtils.getUrlState(scene)),
        fromSpec: getPreviousSpecUrl,
        toSpec: () => nextSpecUrl,
      });
      const injected = injectedVariables(scene);
      previousShadowed = shadowedVariables(scene);
      scene.setState({
        ...newState,
        mode: scene.state.mode,
        editPanel: undefined,
        isDirty: true,
      });
      // Dashboard state is replaced in place losing all edit-only properties.
      // Calling editModeChange rehydrates the panel's edit state (for example isDraggable state)
      scene.applyDashboardMode();

      // The spec never holds the global and folder variables an opted-in dashboard receives: they are
      // injected after a load, so the swap installed a variable set without them. Carry them over
      // before the re-sync below, which keeps their current values and lets them read the URL, then
      // resolve them again in case the spec's own variables now shadow one or no longer do.
      carryInjectedVariables(scene, injected);
      scene.refreshPredefinedVariables().catch((error) => {
        console.error('Failed to inject the cross-dashboard variables after applying a spec', error);
      });

      scene.state.sidebar.refreshAfterRebuild();

      // The swapped-in children have never seen the URL, so url-only state is gone and a tabs
      // layout writes its default over `?dtab=`. Per child rather than for the scene itself: that
      // keeps the dashboard's own keys out of the pass, leaving the re-open below the only path
      // into panel edit.
      syncRebuiltChildrenFromUrl(scene, urlUpdates);

      if (editPanelKey) {
        urlSync?.updateFromUrl({ editPanel: editPanelKey });
      }

      if (performed) {
        refreshSwappedInData(scene);
      }
      performed = true;
    },
    undo: () => {
      // A refresh started by the apply resolved against the spec's variables; the restored set is complete.
      scene.cancelPredefinedVariablesRefresh();
      const outgoingKeys = Object.keys(sceneUtils.getUrlState(scene));
      // A previously pending editor has no state key to overwrite the editor from the rebuilt tree.
      scene.setState({ ...previousState, editPanel: previousState.editPanel, mode: scene.state.mode });
      const restoredSet = sceneGraph.getVariables(scene);
      if (restoredSet instanceof SceneVariableSet) {
        replaceShadowedPredefinedVariables(restoredSet, previousShadowed);
      }
      scene.applyDashboardMode();
      scene.state.sidebar.refreshAfterRebuild();
      // The restored tree is the one the apply replaced, so its spec state can be read from it now.
      const urlUpdates = urlUpdatesForSwap(scene, {
        incoming: sceneUtils.getUrlState(scene),
        outgoingKeys,
        fromSpec: () => nextSpecUrl,
        toSpec: getPreviousSpecUrl,
      });
      syncRebuiltChildrenFromUrl(scene, urlUpdates);
      refreshSwappedInData(scene);
    },
  });
}

/**
 * Swaps `reloaded`, the open dashboard loaded again from the server, onto the open scene in place of
 * a fresh page load: no loading state, and the page keeps its scroll position, URL state, open panel
 * editor and edit mode. Not an edit: there is nothing to undo, and the scene is as stored.
 */
export function swapInReloadedDashboard(scene: DashboardScene, reloaded: DashboardScene): void {
  const incoming = sceneUtils.getUrlState(reloaded);
  const { loadingView, ...newState } = sceneUtils.cloneSceneObjectState(reloaded.state, {
    key: scene.state.key,
    sidebar: scene.state.sidebar,
  });
  // As in applyDashboardSpec: drop an open panel editor, which drives the discarded tree, and re-open it.
  const requestedPanel = scene.urlSync?.getUrlState().editPanel;
  const editPanelKey =
    scene.state.editPanel?.getUrlKey() ?? (typeof requestedPanel === 'string' ? requestedPanel : undefined);
  // eslint-disable-next-line @typescript-eslint/consistent-type-assertions -- narrow the base handler to the dashboard's own, which owns the hold below
  const urlSync = scene.urlSync as DashboardUrlSync | undefined;
  if (editPanelKey) {
    urlSync?.retainEditPanelAcrossRebuild(editPanelKey);
  }
  // An embedded dashboard isn't synced with the page URL, which belongs to the page around it.
  const urlUpdates = scene.state.meta.isEmbedded
    ? {}
    : urlUpdatesForSwap(scene, {
        incoming,
        outgoingKeys: Object.keys(sceneUtils.getUrlState(scene)),
        fromSpec: () => specUrlState(scene),
        toSpec: () => incoming,
      });
  const { isEditing, editable, mode } = scene.state;
  const tabs = openTabs(scene);
  scene.setState({
    ...newState,
    // A fresh load starts in view mode; the page was editing, and goes on editing what it reloaded.
    ...(isEditing ? { isEditing, editable } : {}),
    mode,
    editPanel: undefined,
    isDirty: false,
  });
  scene.applyDashboardMode();
  scene.state.sidebar.refreshAfterRebuild();
  syncRebuiltChildrenFromUrl(scene, urlUpdates);
  // A dashboard without URL sync (an embedded one) keeps its open tabs only in the tree just replaced.
  reopenTabs(scene, tabs);
  if (editPanelKey) {
    urlSync?.updateFromUrl({ editPanel: editPanelKey });
  }
}

/** Copies of the global and folder variables injected into the scene's variable set. */
function injectedVariables(scene: DashboardScene): SceneVariable[] {
  return sceneGraph
    .getVariables(scene)
    .state.variables.filter((variable) => isPredefinedOrigin(variable.state.origin))
    .map((variable) => variable.clone());
}

function shadowedVariables(scene: DashboardScene): SceneVariable[] {
  const variableSet = sceneGraph.getVariables(scene);
  return variableSet instanceof SceneVariableSet ? getShadowedPredefinedVariables(variableSet) : [];
}

/** Adds `injected` to the scene's variable set, except where a variable of the same name is already there. */
function carryInjectedVariables(scene: DashboardScene, injected: SceneVariable[]) {
  const variableSet = sceneGraph.getVariables(scene);
  const present = new Set(variableSet.state.variables.map((variable) => variable.state.name));
  const carried = injected.filter((variable) => !present.has(variable.state.name));
  if (carried.length > 0) {
    variableSet.setState({ variables: [...carried, ...variableSet.state.variables] });
  }
}

// A type import: the tabs layout's module imports this one's, so it is recognized by what it does.
function isTabsLayout(object: SceneObject): object is TabsLayoutManager {
  return 'switchToTab' in object && typeof object.switchToTab === 'function' && 'tabs' in object.state;
}

/** The tab each tabs layout of `scene` has open, in the tree's order. */
function openTabs(scene: DashboardScene): Array<string | undefined> {
  return sceneGraph
    .findAllObjects(scene, isTabsLayout)
    .flatMap((layout) => (isTabsLayout(layout) ? [layout.state.currentTabSlug] : []));
}

/** Opens `tabs` again, in the tree's order, where a tabs layout still has the tab. */
function reopenTabs(scene: DashboardScene, tabs: Array<string | undefined>) {
  const layouts = sceneGraph.findAllObjects(scene, isTabsLayout).filter(isTabsLayout);
  layouts.forEach((layout, i) => {
    const slug = tabs[i];
    if (slug && slug !== layout.state.currentTabSlug && layout.state.tabs.some((tab) => tab.getSlug() === slug)) {
      layout.setState({ currentTabSlug: slug });
    }
  });
}

// Undo and redo swap back a tree whose query runners still hold the data they had when set aside, and
// a runner only re-queries on activation once the time range has moved past that data.
function refreshSwappedInData(scene: DashboardScene) {
  sceneGraph.getTimeRange(scene).onRefresh();
}

/** The URL state of the spec the scene serializes to, rebuilt on its own. */
function specUrlState(scene: DashboardScene): SceneObjectUrlValues {
  return sceneUtils.getUrlState(
    transformSaveModelSchemaV2ToScene(
      buildDashboardWithAccessInfoFromScene(scene, transformSceneToSaveModelSchemaV2(scene))
    )
  );
}

interface SwapUrlState {
  /** The URL state the incoming tree holds before the re-sync. */
  incoming: SceneObjectUrlValues;
  /** The URL keys the outgoing tree owns, so a key the swap removes is considered too. */
  outgoingKeys: string[];
  fromSpec: () => SceneObjectUrlValues;
  toSpec: () => SceneObjectUrlValues;
}

/**
 * The URL params to rewrite before the re-sync: each key whose spec value the swap changes, set to
 * the value the incoming tree holds, so the sync does not read the pre-swap value back. Only keys
 * where the URL disagrees with the incoming tree can need it, so when there are none the spec
 * states are never computed. Keys the URL does not hold are left out, and so are the dashboard's
 * own keys (`editPanel`, `viewPanel`, ...): those are view state no spec sets.
 */
function urlUpdatesForSwap(
  scene: DashboardScene,
  { incoming, outgoingKeys, fromSpec, toSpec }: SwapUrlState
): SceneObjectUrlValues {
  const search = locationService.getSearch();
  const ownKeys = new Set(scene.urlSync?.getKeys());
  const disagreeing = [...new Set([...Object.keys(incoming), ...outgoingKeys])].filter(
    (key) => !ownKeys.has(key) && search.has(key) && !isSameUrlValue(search.getAll(key), incoming[key])
  );
  if (disagreeing.length === 0) {
    return {};
  }

  const from = fromSpec();
  const to = toSpec();
  const updates: SceneObjectUrlValues = {};
  for (const key of disagreeing) {
    if (!isSameUrlValue(from[key], to[key])) {
      updates[key] = incoming[key] ?? null;
    }
  }
  // `time` and `time.window` win over `from`/`to` and no spec carries them.
  if (('from' in updates || 'to' in updates) && search.has('time')) {
    updates.time = null;
    updates['time.window'] = null;
  }
  return updates;
}

/**
 * Re-attaches the swapped-in children to url sync, which restores url-only state, after writing the
 * planned updates so the sync reads the incoming values for the keys the swap changed.
 */
function syncRebuiltChildrenFromUrl(scene: DashboardScene, updates: SceneObjectUrlValues) {
  if (Object.keys(updates).length > 0) {
    locationService.partial(updates, true);
  }
  scene.forEachChild((child) => scene.publishEvent(new NewSceneObjectAddedEvent(child), true));
}

function isSameUrlValue(a: SceneObjectUrlValue, b: SceneObjectUrlValue) {
  const values = (value: SceneObjectUrlValue) => (value == null ? [] : Array.isArray(value) ? value : [value]);
  return isEqual(values(a), values(b));
}
