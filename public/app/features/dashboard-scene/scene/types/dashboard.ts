import { type VizPanel, type SceneObject, type SceneObjectState } from '@grafana/scenes';
import { type Dashboard, type DashboardLink } from '@grafana/schema';
import { type Spec as DashboardV2Spec } from '@grafana/schema/apis/dashboard.grafana.app/v2';
import { type ScopeMeta } from 'app/features/dashboard/state/DashboardModel';
import { type DashboardMeta } from 'app/types/dashboard';

import { type PanelEditor } from '../../panel-edit/PanelEditor';
import { type SceneQuestion } from '../../questions/types';
import { type SavedDashboardView } from '../../savedviews/api';
import { type SavedDashboardViewSpec } from '../../savedviews/types';
import { type DashboardEditView } from '../../settings/utils';
import { type DashboardSidebarLike } from '../../sidebar/types';
import { type DashboardControls } from '../DashboardControls';
import { type DashboardLayoutOrchestrator } from '../DashboardLayoutOrchestrator';
import { type DashboardScene } from '../DashboardScene';
import {
  dashboardModesEnabled,
  dashboardPlanEditingEnabled,
  getDashboardMode,
  isComposerEditing,
  type DashboardMode,
} from '../dashboardModes';
import { type EditablePlan } from '../dashboardPlan';

import { type AnyDashboardLayoutManager, type DashboardLayoutManager } from './DashboardLayoutManager';
import { type LayoutParent } from './LayoutParent';

/** Changes to any field cancel pending view loading. */
export interface DashboardViewState {
  /**
   * Layout of panels. Any kind, because a sibling resource's layout manager (the notebook) also
   * rides this scene and serializes its own kind rather than a dashboard layout kind.
   */
  body: AnyDashboardLayoutManager;
  /** True when editing */
  isEditing?: boolean;
  mode?: DashboardMode;
  /** Panel to inspect */
  inspectPanelKey?: string;
  /** Panel key to view in fullscreen */
  viewPanel?: string;
  /** Edit view */
  editview?: DashboardEditView;
  /** Edit panel */
  editPanel?: PanelEditor;
  /** Scene object that handles the current drawer or modal */
  overlay?: SceneObject;
  /** Share view */
  shareView?: string;
}

interface DashboardLoadingState {
  /** The view whose implementation is being loaded. */
  loadingView?: keyof DashboardViewState;
}

export interface DashboardSceneState extends SceneObjectState, DashboardViewState, DashboardLoadingState {
  /** Dashboard-specific preferences **/
  preferences?: DashboardScenePreferences;

  /** The title */
  title: string;
  /** The description */
  description?: string;
  /** Tags */
  tags?: string[];
  /** Links */
  links: DashboardLink[];
  /** Is editable */
  editable?: boolean;
  /** Allows disabling grid lazy loading */
  preload?: boolean;
  /** Questions viewers can run on the dashboard, offered by plugins in the dashboard controls */
  questions?: SceneQuestion[];
  /** A uid when saved */
  uid?: string;
  /** @experimental */
  scopeMeta?: ScopeMeta;
  /** NavToolbar actions */
  actions?: SceneObject[];
  /** Fixed row at the top of the canvas with for example variables and time range controls */
  controls?: DashboardControls;
  /** True when user made a change */
  isDirty?: boolean;
  /** meta flags */
  meta: Omit<DashboardMeta, 'isNew'>;
  /** Version of the dashboard */
  version?: number;
  /** Renders panels in grid and filtered */
  panelSearch?: string;
  /** How many panels to show per row for search results */
  panelsPerRow?: number;
  /** options pane */
  sidebar: DashboardSidebarLike;
  /** Manages dragging/dropping of layout items */
  layoutOrchestrator: DashboardLayoutOrchestrator;
  /** True while default variables from datasources are being loaded */
  defaultVariablesLoading?: boolean;
  /** True while default links from datasources are being loaded */
  defaultLinksLoading?: boolean;
  /**
   * Set while a dashboard plan is being previewed: panels stay query-less placeholders and the
   * toolbar shows only the plan banner (Build/Dismiss) in place of the normal actions.
   */
  planning?: DashboardPlanningState;
  /**
   * In `composer` mode: whether Composer is over Editing (it writes, inside the edit session) or over
   * Viewing (it only asks, and there is nothing to save). Unset outside Composer.
   */
  composerEditing?: boolean;
  /** Saved Dashboard Views for this dashboard, fetched once on load (see loadSavedViews.ts). */
  savedViews?: SavedDashboardView[];
  /** metadata.name of the currently-applied Saved View, if any — mirrors `?viewFilter=`. */
  viewFilter?: string;
  /**
   * Time range and variable state captured on the first URL sync pass. Saved views fall back to
   * this for anything they don't capture.
   */
  savedViewBaseline?: SavedDashboardViewSpec;
}

export function isFullDashboardEditing(state: Pick<DashboardSceneState, 'mode' | 'isEditing'>): boolean {
  const mode = getDashboardMode(state);
  return Boolean(state.isEditing && mode !== 'composer' && (!dashboardModesEnabled() || mode === 'edit'));
}

/** A plan preview stays in view mode, but its layout can still be arranged by hand. */
export function isArrangingPlan(state: Pick<DashboardSceneState, 'planning'>): boolean {
  return state.planning?.phase === 'preview' && dashboardPlanEditingEnabled();
}

/**
 * Whether rows, tabs and panels can be dragged, and panels resized. Over Composer's Editing they can: Composer's
 * overlay holds presses while a pick is pending, so by hand it is for when none is (the Pointer tool).
 */
export function canArrangeLayout(
  state: Pick<DashboardSceneState, 'mode' | 'isEditing' | 'planning' | 'composerEditing'>
): boolean {
  return isFullDashboardEditing(state) || isArrangingPlan(state) || isComposerEditing(state);
}

export function canDuplicateOrRemovePanels(
  state: Pick<DashboardSceneState, 'mode' | 'isEditing' | 'composerEditing'>
): boolean {
  return isFullDashboardEditing(state) || isComposerEditing(state);
}

export function isDashboardReviewing(state: Pick<DashboardSceneState, 'mode' | 'isEditing'>): boolean {
  const mode = getDashboardMode(state);
  return mode === 'composer' || (dashboardModesEnabled() && mode !== 'edit');
}

interface DashboardPlanningBase {
  /** Identifies the plan being previewed, so a stale request against a superseded plan can be refused. */
  planId: string;
  /** Title of the plan being previewed, shown in the banner. */
  planTitle: string;
}

/** The plan rendered with sample data, waiting for the user to build or dismiss it. */
export interface DashboardPlanPreviewState extends DashboardPlanningBase {
  phase: 'preview';
  /** Build the plan: attach real queries to the scaffolded panels. */
  onBuild: () => void;
  /** Discard the plan and remove its scaffolded panels. */
  onDismiss: () => void;
  /**
   * With plan editing on, the preview owns the plan: arranging the layout by hand changes it here,
   * and Build makes the dashboard from it.
   */
  editable?: EditablePlan;
}

/**
 * The user chose Build and the builder has not written anything yet. The dashboard shows a
 * loading screen, with nothing left to decide, until the build's first write replaces it or
 * END_PLANNING clears it.
 */
interface DashboardPlanBuildingState extends DashboardPlanningBase {
  phase: 'building';
}

export type DashboardPlanningState = DashboardPlanPreviewState | DashboardPlanBuildingState;

interface DashboardScenePreferences {
  defaultLayoutTemplate?: DashboardLayoutManager;
}

export interface DashboardSceneLike extends SceneObject<DashboardSceneState>, LayoutParent {
  isDashboardScene: boolean;

  copyPanel(vizPanel: VizPanel): void;

  getDefaultLayout(): DashboardLayoutManager | undefined;

  getInitialSaveModel(): Dashboard | DashboardV2Spec | undefined;

  isLibraryPanel(vizPanel: VizPanel): boolean;

  isV2(): boolean;
}

export function isDashboardSceneLike(obj: unknown): obj is DashboardSceneLike {
  return typeof obj === 'object' && obj !== null && 'isDashboardScene' in obj && obj.isDashboardScene === true;
}

/**
 * Narrows to DashboardScene without importing it at runtime, for code that DashboardScene imports, such as the panel
 * renderers. Only DashboardScene sets the isDashboardScene marker.
 */
export function isDashboardScene(obj: unknown): obj is DashboardScene {
  return isDashboardSceneLike(obj);
}

/**
 * Whether the dashboard on screen uses the v2 schema. Panel option expressions only resolve there,
 * because only v2 dashboards show and edit them.
 *
 * This reads the global scene context, so it assumes one scene holds the screen. A notebook or
 * dashboard a plugin embeds takes that context while it's mounted, and every panel then follows the
 * embedded scene, not its own dashboard. Deciding per panel needs `applyFieldOverrides` to know which
 * panel it runs for.
 */
export function isActiveDashboardV2(): boolean {
  const scene: SceneObject | undefined = window.__grafanaSceneContext;
  const root = scene?.getRoot();
  return isDashboardSceneLike(root) && root.isV2();
}

export function getDashboardSceneLike(sceneObject: SceneObject): DashboardSceneLike {
  const root = sceneObject.getRoot();

  if (isDashboardSceneLike(root)) {
    return root;
  }

  throw new Error('SceneObject root is not a DashboardSceneLike object');
}
