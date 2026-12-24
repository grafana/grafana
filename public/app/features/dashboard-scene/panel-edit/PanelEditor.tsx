import deepEqual from 'fast-deep-equal';
import type * as H from 'history';
import { debounce } from 'lodash';

import { type NavIndex, type PanelPlugin } from '@grafana/data';
import { t } from '@grafana/i18n';
import { config, locationService, reportInteraction } from '@grafana/runtime';
import { FlagKeys, getFeatureFlagClient } from '@grafana/runtime/internal';
import {
  NewSceneObjectAddedEvent,
  PanelBuilders,
  type SceneComponentProps,
  type SceneDataProvider,
  type SceneObject,
  SceneDataTransformer,
  sceneGraph,
  SceneObjectBase,
  type SceneObjectRef,
  type SceneObjectState,
  SceneObjectStateChangedEvent,
  SceneQueryRunner,
  sceneUtils,
  type VizPanel,
} from '@grafana/scenes';
import { type Panel } from '@grafana/schema';
import { isDashboardNewLayoutsEnabled } from 'app/features/dashboard/api/utils';
import { OptionFilter } from 'app/features/dashboard/components/PanelEditor/OptionsPaneOptions';
import { getLastUsedDatasourceFromStorage } from 'app/features/dashboard/utils/dashboard';
import { saveLibPanel } from 'app/features/library-panels/state/api';
import { vizSuggestionsTracker } from 'app/features/panel/components/VizTypePicker/interactions';
import { createDefaultQuery } from 'app/features/query/state/queryDefaults';

import { ConditionalRenderingGroup } from '../conditional-rendering/group/ConditionalRenderingGroup';
import { DashboardSceneChangeTracker } from '../saving/DashboardSceneChangeTracker';
import { type LibraryPanelBehavior } from '../scene/LibraryPanelBehavior';
import { UNCONFIGURED_PANEL_PLUGIN_ID } from '../scene/UnconfiguredPanel';
import { AutoGridItem } from '../scene/layout-auto-grid/AutoGridItem';
import { DashboardGridItem } from '../scene/layout-default/DashboardGridItem';
import {
  type AdHocTransformationsByPanelKey,
  collectAdHocTransformations,
  restoreAdHocTransformations,
} from '../scene/panel-actions/adHocTransformations';
import { getUpdatedHoverHeader } from '../scene/panel-timerange/utils';
import { type DashboardLayoutItem, isDashboardLayoutItem } from '../scene/types/DashboardLayoutItem';
import { serializeAutoGridItem } from '../serialization/layoutSerializers/AutoGridLayoutSerializer';
import { vizPanelToPanel } from '../serialization/transformSceneToSaveModel';
import { DashboardEditActionEvent, type DashboardEditActionEventPayload } from '../sidebar/events';
import { SIDEBAR_COLLAPSED_KEY } from '../sidebar/shared';
import { clearDefaultQuery } from '../utils/clearDefaultQuery';
import { findVizPanelByKey } from '../utils/findVizPanel';
import { DashboardInteractions } from '../utils/interactions';
import { getEmptyQueryRunnerState } from '../utils/queryRunnerState';
import { getDashboardSceneFor, getLibraryPanelBehavior, isInV2Dashboard } from '../utils/utils';
import { getPanelIdForVizPanel } from '../utils/utils-panels';

import { DataProviderSharer } from './PanelDataPane/DataProviderSharer';
import { type PanelDataPane } from './PanelDataPane/PanelDataPane';
import { createPanelDataPane } from './PanelDataPane/PanelDataPaneFactory';
import { type PanelDataPaneNext } from './PanelEditNext/PanelDataPaneNext';
import { PanelEditorRendererNext } from './PanelEditNext/PanelEditorRendererNext';
import { QueryCoauthoringSessionEngine } from './PanelEditNext/QueryEditor/coauthoring/QueryCoauthoringSessionEngine';
import { trackEditorVersionToggle } from './PanelEditNext/tracking';
import { PanelEditorRenderer } from './PanelEditorRenderer';
import { PanelOptionsPane } from './PanelOptionsPane';
import { diffPanelEditSnapshots, type PanelEditSnapshot, takePanelEditSnapshot } from './panelEditChanges';

/**
 * Properties of the panel_edit_closed and panel_edit_discarded interactions.
 * Every value is a low-cardinality literal: never add titles, queries or option values here.
 */
interface PanelEditSummary {
  changed: boolean;
  changed_options: boolean;
  changed_field_config: boolean;
  changed_overrides: boolean;
  changed_queries: boolean;
  changed_transformations: boolean;
  changed_panel_info: boolean;
  changed_repeat: boolean;
  // The dashboard or the library panel was saved from inside the editor.
  saved_in_editor: boolean;
  panel_type: string;
  panel_id: number;
  is_new_panel: boolean;
  is_library_panel: boolean;
  // Bursts of query edits made in either query editor; see recordQueryEdit.
  query_change_count: number;
  query_editor: 'classic' | 'next';
  // Same key every dashboards_* interaction carries, so these events split by layout the same way.
  isDynamicDashboard: boolean;
}

const QUERY_EDIT_BURST_MS = 2000;

export interface PanelEditorState extends SceneObjectState {
  isNewPanel: boolean;
  isDirty?: boolean;
  optionsPane?: PanelOptionsPane;
  dataPane?: PanelDataPane | PanelDataPaneNext;
  panelRef: SceneObjectRef<VizPanel>;
  showLibraryPanelSaveModal?: boolean;
  showLibraryPanelUnlinkModal?: boolean;
  tableView?: VizPanel;
  pluginLoadError?: string;
  /**
   * Waiting for library panel or panel plugin to load
   */
  isInitializing?: boolean;
  /**
   * Enable the v2 query editor experience
   */
  useQueryExperienceNext?: boolean;
}

interface PanelLayoutSnapshot extends SceneObjectState {
  body?: VizPanel;
  repeatedPanels?: VizPanel[];
  variableName?: string;
  conditionalRendering?: ConditionalRenderingGroup;
  repeatedConditionalRendering?: ConditionalRenderingGroup[];
}

export class PanelEditor extends SceneObjectBase<PanelEditorState> {
  static Component = ({ model }: SceneComponentProps<PanelEditor>) => {
    const { useQueryExperienceNext } = model.useState();
    return useQueryExperienceNext ? <PanelEditorRendererNext model={model} /> : <PanelEditorRenderer model={model} />;
  };

  private _layoutItemState?: PanelLayoutSnapshot;
  private _layoutItemAdHocTransformations?: AdHocTransformationsByPanelKey;
  private _editActions: DashboardEditActionEventPayload[] = [];
  private _layoutItem: DashboardLayoutItem;
  private _originalSaveModel!: Panel;
  private _reloadBaseline!: ReturnType<PanelEditor['getReloadModel']>;
  private _changesHaveBeenMade = false;
  // Analytics only: the baseline excludes what the editor itself sets up (default query, plugin defaults),
  // unlike _originalSaveModel, so it can tell which areas the user changed.
  private _changeBaseline!: PanelEditSnapshot;
  // A discard after a save inside the editor only reverts what changed since that save.
  private _savedBaseline?: PanelEditSnapshot;
  private _savedInEditor = false;
  private _libraryPanelSave?: Promise<void>;
  private _discardSummary?: PanelEditSummary;
  private _queryChangeCount = 0;
  private _lastQueryEditAt = -Infinity;

  public constructor(state: PanelEditorState) {
    super(state);

    const panel = this.state.panelRef.resolve();
    const layoutItem = panel.parent;
    if (!layoutItem || !isDashboardLayoutItem(layoutItem)) {
      throw new Error('Panel must have a parent of type DashboardLayoutItem');
    }

    this._layoutItem = layoutItem;

    this.setOriginalState(this.state.panelRef);
    this.resetChangeBaseline();
    this.addActivationHandler(this._activationHandler.bind(this));
  }

  private _activationHandler() {
    const panel = this.state.panelRef.resolve();
    const dashboard = getDashboardSceneFor(this);

    // Clear any panel selection when entering panel edit mode.
    // Need to clear selection here since selection is activated when panel edit mode is entered through the panel actions menu. This causes sidebar panel editor to be open when exiting panel edit mode
    dashboard.state.sidebar.clearSelection();

    if (panel.state.pluginId === UNCONFIGURED_PANEL_PLUGIN_ID) {
      const isPaneCollapsed = sessionStorage.getItem(SIDEBAR_COLLAPSED_KEY) === 'true';
      if (isPaneCollapsed) {
        panel.changePluginType('timeseries');
      }
    }

    // Each activation is a separate visit for the close event.
    this._discardSummary = undefined;
    this._savedInEditor = false;
    this._savedBaseline = undefined;
    this._queryChangeCount = 0;
    this._lastQueryEditAt = -Infinity;
    this.resetChangeBaseline();

    // Splitter layout and table view changes remount the preview; keep its event subscriptions alive.
    this._subs.add(this._layoutItem.activate());
    this._subs.add(panel.activate());

    // An already-active provider may be owned by panel notices rather than the panel.
    let deactivateData = panel.state.$data?.activate();
    this._subs.add(() => deactivateData?.());

    this._subs.add(
      this._layoutItem.subscribeToEvent(DashboardEditActionEvent, ({ payload }) => {
        // TODO add support for undo/redo within panel edit
        payload.perform();
        if (isInConditionalRendering(payload.source)) {
          this._editActions.push(payload);
        }
      })
    );

    // Listen for panel plugin changes
    this._subs.add(
      panel.subscribeToState((n, p) => {
        if (n.$data !== p.$data) {
          QueryCoauthoringSessionEngine.get(panel)?.dispose();
          deactivateData?.();
          deactivateData = n.$data?.activate();
        }
        if (n.pluginId !== p.pluginId) {
          this.waitForPlugin();
        }
      })
    );

    if (!this.state.isInitializing) {
      this._setupChangeDetection();
    }

    this.waitForPlugin();

    return () => {
      QueryCoauthoringSessionEngine.get(panel)?.dispose();
      this.commitChanges();
      reportInteraction('panel_edit_closed', {
        ...(this._discardSummary ?? this.getEditSummary()),
        outcome: this._discardSummary ? 'discarded' : 'kept',
      });
    };
  }

  private resetChangeBaseline() {
    this._changeBaseline = takePanelEditSnapshot(this.state.panelRef.resolve(), this._layoutItem);
  }

  // The close event compares with when the visit started, so changes saved from inside the editor still count.
  private getEditSummary(baseline = this._changeBaseline): PanelEditSummary {
    const panel = this.getPanel();
    const areas = diffPanelEditSnapshots(baseline, takePanelEditSnapshot(panel, this._layoutItem));

    return {
      changed: Object.values(areas).some(Boolean),
      changed_options: areas.options,
      changed_field_config: areas.field_config,
      changed_overrides: areas.overrides,
      changed_queries: areas.queries,
      changed_transformations: areas.transformations,
      changed_panel_info: areas.panel_info,
      changed_repeat: areas.repeat,
      saved_in_editor: this._savedInEditor,
      panel_type: panel.state.pluginId,
      panel_id: getPanelIdForVizPanel(panel),
      is_new_panel: this.state.isNewPanel,
      is_library_panel: getLibraryPanelBehavior(panel) !== undefined,
      query_change_count: this._queryChangeCount,
      query_editor: this.state.useQueryExperienceNext ? 'next' : 'classic',
      isDynamicDashboard: isDashboardNewLayoutsEnabled(),
    };
  }

  private commitChanges() {
    if (this._discardSummary || (!this.state.isDirty && !this._changesHaveBeenMade)) {
      // Nothing to commit
      return;
    }

    const panel = this.state.panelRef.resolve();
    if (findVizPanelByKey(getDashboardSceneFor(this), panel.state.key) !== panel) {
      // Our tree was replaced wholesale (APPLY_SPEC and the json/code editors rebuild the scene),
      // so there is nothing to commit onto: the edit action below would be sourced from a layout
      // item that never activates again, and the sidebar retries an inactive source forever.
      return;
    }

    const layoutItem = this._layoutItem;

    if (layoutItem instanceof DashboardGridItem) {
      layoutItem.handleEditChange();
    }

    // Temp fix for old edit mode
    if (layoutItem instanceof DashboardGridItem && !isDashboardNewLayoutsEnabled()) {
      return;
    }

    const layoutState: PanelLayoutSnapshot = layoutItem.state;
    const changedState = sceneUtils.cloneSceneObjectState(layoutState, {
      repeatedPanels: layoutState.repeatedPanels,
      repeatedConditionalRendering: layoutState.repeatedConditionalRendering,
    });
    shareData(layoutState.body?.state.$data, changedState.body?.state.$data);
    const changedAdHocTransformations = collectAdHocTransformations(layoutItem);
    const originalState = this._layoutItemState!;
    const originalAdHocTransformations = this._layoutItemAdHocTransformations;
    const editActions = this._editActions;
    this._editActions = [];
    let isApplied = true;

    const editAction = new DashboardEditActionEvent({
      meta: { actionId: 'panel.edit' },
      description: t('dashboard.edit-actions.panel-edit', 'Panel changes'),
      source: layoutItem,
      perform: () => {
        // Because panel edit makes changes directly to layout item & panel
        // we only need to do this in case we want to re-perform after undo
        if (isApplied) {
          return;
        }
        isApplied = true;
        editActions.forEach((action) => action.perform());
        setLayoutItemState(layoutItem, changedState, changedAdHocTransformations);
      },
      undo: () => {
        isApplied = false;
        undoEditActions(editActions);
        setLayoutItemState(layoutItem, originalState, originalAdHocTransformations);
      },
    });

    // sadly we cannot publish this event directly here as the main dashboard edit / undo system
    // is not active while panel edit is active so we have to let the sidebar (which owns undo/redo)
    // publish this event when it activates
    const dashboard = getDashboardSceneFor(this);
    if (this.state.isDirty) {
      dashboard.recordEditMutation();
    }
    dashboard.state.sidebar.setPanelEditAction(editAction);
  }

  public waitForPlugin(retry = 0) {
    const panel = this.getPanel();
    const plugin = panel.getPlugin();

    if (!plugin || plugin.meta.id !== panel.state.pluginId) {
      if (retry < 100) {
        setTimeout(() => this.waitForPlugin(retry + 1), retry * 10);
      } else {
        this.setState({ pluginLoadError: 'Failed to load panel plugin' });
      }
      return;
    }

    this.gotPanelPlugin(plugin);
  }

  public hasUnsavedChangesForReload(): boolean {
    const { subtitle, ...current } = this.getReloadModel(this.getPanel());
    const { subtitle: originalSubtitle, ...original } = this._reloadBaseline;
    return !deepEqual(original, current) || (isInV2Dashboard(this._layoutItem) && subtitle !== originalSubtitle);
  }

  public hasUnsavedLibraryPanelChanges(): boolean {
    const panel = this.getPanel();
    return (
      getLibraryPanelBehavior(panel) !== undefined &&
      !this._discardSummary &&
      findVizPanelByKey(getDashboardSceneFor(this), panel.state.key) === panel &&
      (Boolean(this.state.isDirty) ||
        !deepEqual(this._reloadBaseline.libraryContent, this.getLibraryPanelContent(panel)))
    );
  }

  private getLibraryPanelContent(panel: VizPanel) {
    if (!getLibraryPanelBehavior(panel)) {
      return undefined;
    }

    const content = vizPanelToPanel(panel.clone({ $behaviors: undefined }));
    if (!getFeatureFlagClient().getBooleanValue(FlagKeys.PreferLibraryPanelTitle, false)) {
      delete content.title;
    }
    return content;
  }

  private getReloadModel(panel: VizPanel) {
    const gridItem = this._layoutItem instanceof DashboardGridItem ? this._layoutItem : undefined;
    // The dashboard serializer only emits a reference for a linked panel. Reload also loses its shared draft.
    const libraryContent = this.getLibraryPanelContent(panel);
    return {
      panel: vizPanelToPanel(panel, undefined, false, gridItem),
      libraryContent,
      subtitle: libraryContent ? undefined : panel.state.subtitle,
      layout: this._layoutItem instanceof AutoGridItem ? serializeAutoGridItem(this._layoutItem) : undefined,
      repeat:
        libraryContent && gridItem?.state.variableName
          ? {
              variable: gridItem.state.variableName,
              direction: gridItem.state.repeatDirection,
              maxPerRow: gridItem.state.maxPerRow,
            }
          : undefined,
    };
  }

  private setOriginalState(panelRef: SceneObjectRef<VizPanel>, dashboardSaved = false) {
    const panel = panelRef.resolve();

    const reloadModel = this.getReloadModel(panel);
    const originalPanel = this._layoutItemState?.body;
    const layoutState: PanelLayoutSnapshot = sceneUtils.cloneSceneObjectState(this._layoutItem.state);
    const keepLibraryContent =
      dashboardSaved &&
      reloadModel.libraryContent &&
      originalPanel &&
      !deepEqual(reloadModel.libraryContent, this._reloadBaseline.libraryContent);

    if (keepLibraryContent) {
      // Discard should restore the published content inside the saved layout, including repeated instances.
      layoutState.body = cloneLibraryContentForInstance(originalPanel, panel);
      layoutState.repeatedPanels = layoutState.repeatedPanels?.map((instance) =>
        cloneLibraryContentForInstance(originalPanel, instance)
      );
    } else {
      this._layoutItemAdHocTransformations = collectAdHocTransformations(this._layoutItem);
    }

    // Saving the dashboard leaves shared library edits unpublished.
    if (dashboardSaved && reloadModel.libraryContent) {
      reloadModel.libraryContent = this._reloadBaseline.libraryContent;
      if (!isInV2Dashboard(this._layoutItem)) {
        reloadModel.repeat = this._reloadBaseline.repeat;
      }
    }
    this._reloadBaseline = reloadModel;
    this._originalSaveModel = vizPanelToPanel(panel);
    this._layoutItemState = layoutState;
    this._editActions = [];
  }

  /**
   * Useful for testing to turn on debounce
   */
  public debounceSaveModelDiff = true;

  /**
   * Subscribe to state changes and check if the save model has changed
   */
  private _setupChangeDetection() {
    const panel = this.state.panelRef.resolve();
    const performSaveModelDiff = () => {
      this.setState({ isDirty: !deepEqual(this._originalSaveModel, vizPanelToPanel(panel)) });
    };

    const performSaveModelDiffDebounced = this.debounceSaveModelDiff
      ? debounce(performSaveModelDiff, 250)
      : performSaveModelDiff;

    const handleStateChange = (event: SceneObjectStateChangedEvent) => {
      if (DashboardSceneChangeTracker.isUpdatingPersistedState(event)) {
        performSaveModelDiffDebounced();
      }
    };

    // Subscribe to state changes on the parent (layout item) so we do not miss state changes on the layout item
    this._subs.add(this._layoutItem.subscribeToEvent(SceneObjectStateChangedEvent, handleStateChange));
  }

  public getPanel(): VizPanel {
    return this.state.panelRef?.resolve();
  }

  private gotPanelPlugin(plugin: PanelPlugin) {
    const panel = this.getPanel();

    // First time initialization
    if (this.state.isInitializing) {
      this.setOriginalState(this.state.panelRef);
      this._setupChangeDetection();
      this._updateDataPane(plugin);
      // The editor may install a default query while opening an untouched panel.
      this._reloadBaseline = this.getReloadModel(panel);
      this.resetChangeBaseline();

      // Setup options pane
      const optionsPane = new PanelOptionsPane({
        panelRef: this.state.panelRef,
        searchQuery: '',
        listMode: OptionFilter.All,
        isVizPickerOpen: panel.state.pluginId === UNCONFIGURED_PANEL_PLUGIN_ID,
        isNewPanel: this.state.isNewPanel,
      });

      this.setState({ optionsPane, isInitializing: false });
    } else {
      // plugin changed after first time initialization
      // Just update data pane
      this._updateDataPane(plugin);
    }

    // If switching plugin when tableView is enabled, then disable it
    if (this.state.tableView) {
      this.setState({ tableView: undefined });
    }
  }

  private _updateDataPane(plugin: PanelPlugin) {
    const skipDataQuery = plugin.meta.skipDataQuery;

    const panel = this.state.panelRef.resolve();

    if (skipDataQuery) {
      this.removeDataPane();

      if (panel.state.$data) {
        panel.setState({ $data: undefined });
      }
    }

    if (!skipDataQuery) {
      if (plugin.meta.skipDefaultQuery && this.state.isNewPanel && this.state.isInitializing) {
        clearDefaultQuery(panel);
      }

      if (!this.state.dataPane) {
        const dataPane = createPanelDataPane(this.getPanel(), this.state.useQueryExperienceNext);
        this.setState({ dataPane });
        this.publishEvent(new NewSceneObjectAddedEvent(dataPane), true);
      }

      if (!panel.state.$data) {
        let ds = getLastUsedDatasourceFromStorage(getDashboardSceneFor(this).state.uid!)?.datasourceUid;
        if (!ds) {
          ds = config.defaultDatasource;
        }

        panel.setState({
          $data: new SceneDataTransformer({
            $data: new SceneQueryRunner({
              datasource: {
                uid: ds,
              },
              ...(plugin.meta.skipDefaultQuery ? getEmptyQueryRunnerState() : { queries: [createDefaultQuery()] }),
            }),
            transformations: [],
          }),
        });
      }
    }
  }

  private removeDataPane() {
    if (this.state.dataPane) {
      locationService.partial({ tab: null }, true);
      this.setState({ dataPane: undefined });
    }
  }

  public getUrlKey() {
    return this.getPanelId().toString();
  }

  public getPanelId() {
    return getPanelIdForVizPanel(this.state.panelRef.resolve());
  }

  public getPageNav(location: H.Location, navIndex: NavIndex) {
    const dashboard = getDashboardSceneFor(this);

    return {
      text: t('dashboard-scene.panel-editor.text.edit-panel', 'Edit panel'),
      parentItem: dashboard.getPageNav(location, navIndex),
    };
  }

  public onDiscard = () => {
    this.discardChanges();
    locationService.partial({ editPanel: null });
  };

  public discardChanges() {
    // Summarize before reverting, while the discarded changes are still on the panel. Discarding a new panel
    // removes it, saved or not, so it drops everything since the editor opened.
    this._discardSummary = this.getEditSummary(this.state.isNewPanel ? undefined : this._savedBaseline);
    reportInteraction('panel_edit_discarded', { ...this._discardSummary });
    this.setState({ isDirty: false });

    const panel = this.state.panelRef.resolve();
    const dashboard = getDashboardSceneFor(this);

    // clear pending suggestions
    vizSuggestionsTracker.record(panel.state.key!, undefined);

    if (this.state.isNewPanel) {
      dashboard.removePanel(panel);
    } else {
      // Revert any layout element changes
      this.removeDataPane();
      undoEditActions(this._editActions);
      setLayoutItemState(this._layoutItem, this._layoutItemState!, this._layoutItemAdHocTransformations);
    }
    this._editActions = [];
  }

  /**
   * Called when a query editor changes a query. Editors report every keystroke, so edits less than
   * QUERY_EDIT_BURST_MS apart count once: the count says how often someone went back to a query.
   */
  public recordQueryEdit(now = Date.now()) {
    if (now - this._lastQueryEditAt > QUERY_EDIT_BURST_MS) {
      this._queryChangeCount++;
    }
    this._lastQueryEditAt = now;
  }

  public dashboardSaved() {
    this._savedInEditor = true;
    this.setOriginalState(this.state.panelRef, true);
    this._savedBaseline = takePanelEditSnapshot(this._layoutItemState?.body ?? this.getPanel(), this._layoutItem);
    this.setState({ isDirty: false });

    // Remember that we have done changes
    this._changesHaveBeenMade = true;
  }

  public getLibraryPanelBehavior(): LibraryPanelBehavior | undefined {
    return getLibraryPanelBehavior(this.getPanel());
  }

  public copyPublishedLibraryPanelTo(layout: SceneObject) {
    const publishedPanel = this._layoutItemState?.body;
    const libraryUid = this.getLibraryPanelBehavior()?.state.uid;
    if (!publishedPanel || !libraryUid || getLibraryPanelBehavior(publishedPanel)?.state.uid !== libraryUid) {
      return;
    }

    const instance = findVizPanelByKey(layout, publishedPanel.state.key);
    if (!instance || getLibraryPanelBehavior(instance)?.state.uid !== libraryUid) {
      return;
    }

    const item = instance.parent;
    if (item instanceof AutoGridItem || item instanceof DashboardGridItem) {
      item.setState({
        body: cloneLibraryContentForInstance(publishedPanel, instance),
        repeatedPanels: item.state.repeatedPanels?.map((repeat) =>
          cloneLibraryContentForInstance(publishedPanel, repeat)
        ),
      });
    }
  }

  public onSaveLibraryPanel = () => {
    this.setState({ showLibraryPanelSaveModal: true });
    this.reportLibraryPanelAction('save_library_panel');
  };

  private reportLibraryPanelAction(item: 'save_library_panel' | 'unlink_library_panel') {
    const panel = this.getPanel();
    DashboardInteractions.panelActionClicked(item, getPanelIdForVizPanel(panel), 'panel_editor', panel.state.pluginId);
  }

  public saveLibraryPanel() {
    this._libraryPanelSave ??= this.publishLibraryPanel().finally(() => {
      this._libraryPanelSave = undefined;
    });
    return this._libraryPanelSave;
  }

  private async publishLibraryPanel() {
    const dashboard = getDashboardSceneFor(this);
    await saveLibPanel(this.getPanel());
    this._savedInEditor = true;
    if (this._layoutItem instanceof AutoGridItem || this._layoutItem instanceof DashboardGridItem) {
      this._layoutItem.handleEditChange();
    }
    this.setOriginalState(this.state.panelRef);
    dashboard.updateSavedLibraryPanel(this);
    this.setState({ isDirty: false });
  }

  public onConfirmSaveLibraryPanel = async () => {
    const dashboard = getDashboardSceneFor(this);
    await this.saveLibraryPanel();
    if (dashboard.state.editPanel === this) {
      locationService.partial({ editPanel: null });
    }
  };

  public onDismissLibraryPanelSaveModal = () => {
    this.setState({ showLibraryPanelSaveModal: false });
  };

  public onUnlinkLibraryPanel = () => {
    this.setState({ showLibraryPanelUnlinkModal: true });
    this.reportLibraryPanelAction('unlink_library_panel');
  };

  public onDismissUnlinkLibraryPanelModal = () => {
    this.setState({ showLibraryPanelUnlinkModal: false });
  };

  public onConfirmUnlinkLibraryPanel = () => {
    const libPanelBehavior = getLibraryPanelBehavior(this.getPanel());
    if (!libPanelBehavior) {
      return;
    }

    libPanelBehavior.unlink();

    this.setState({ showLibraryPanelUnlinkModal: false });
  };

  public onToggleTableView = () => {
    if (this.state.tableView) {
      this.setState({ tableView: undefined });
      return;
    }

    const panel = this.state.panelRef.resolve();
    const dataProvider = panel.state.$data;
    if (!dataProvider) {
      return;
    }

    this.setState({
      tableView: PanelBuilders.table()
        .setTitle('')
        .setOption('showTypeIcons', true)
        .setOption('showHeader', true)
        .setData(new DataProviderSharer({ source: dataProvider.getRef() }))
        .build(),
    });
  };

  /**
   * Toggle between v1 and v2 query editor.
   */
  public onToggleQueryEditorVersion = () => {
    const newUseQueryExperienceNext = !this.state.useQueryExperienceNext;
    trackEditorVersionToggle(newUseQueryExperienceNext ? 'upgrade' : 'downgrade');
    const dataPane = createPanelDataPane(this.getPanel(), newUseQueryExperienceNext);

    this.setState({
      useQueryExperienceNext: newUseQueryExperienceNext,
      dataPane,
    });

    // This is to notify UrlSyncManager that a new object has been added to scene that requires url sync
    this.publishEvent(new NewSceneObjectAddedEvent(dataPane), true);
  };
}

function cloneLibraryContentForInstance(publishedPanel: VizPanel, instance: VizPanel) {
  const title = getFeatureFlagClient().getBooleanValue(FlagKeys.PreferLibraryPanelTitle, false)
    ? publishedPanel.state.title
    : instance.state.title;
  return publishedPanel.clone({
    key: instance.state.key,
    repeatSourceKey: instance.state.repeatSourceKey,
    $variables: instance.state.$variables?.clone(),
    title,
    hoverHeader: getUpdatedHoverHeader(title ?? '', publishedPanel.state.$timeRange?.state),
  });
}

function setLayoutItemState(
  layoutItem: DashboardLayoutItem,
  snapshot: PanelLayoutSnapshot,
  baseline?: AdHocTransformationsByPanelKey
) {
  const adHocTransformations = collectAdHocTransformations(layoutItem);
  const state = getRestoredLayoutItemState(layoutItem, snapshot);
  const libraryPanel = state.body && getLibraryPanelBehavior(state.body);
  if (libraryPanel && state.variableName && layoutItem instanceof DashboardGridItem) {
    // Start repeat sizing from the live height so variable expansion does not move neighbours twice.
    layoutItem.setState({ ...state, height: layoutItem.state.height });
    layoutItem.handleEditChange();
  } else {
    layoutItem.setState(state);
  }
  if (layoutItem instanceof DashboardGridItem) {
    sceneGraph.getLayout(layoutItem)?.forceRender();
  }
  if (libraryPanel && layoutItem instanceof AutoGridItem) {
    layoutItem.handleEditChange();
    const { body, conditionalRendering, repeatedConditionalRendering, repeatedPanels } = layoutItem.state;
    conditionalRendering?.setTarget(body);
    repeatedConditionalRendering?.forEach((group, index) => group.setTarget(repeatedPanels?.[index]));
  }
  restoreAdHocTransformations(layoutItem, adHocTransformations, baseline);
}

function getRestoredLayoutItemState(layoutItem: DashboardLayoutItem, snapshot: PanelLayoutSnapshot) {
  const { body, conditionalRendering }: PanelLayoutSnapshot = layoutItem.state;
  const { repeatedPanels, repeatedConditionalRendering } = snapshot;
  const kept: PanelLayoutSnapshot = { repeatedPanels, repeatedConditionalRendering };

  if (body && snapshot.body && body.state.key === snapshot.body.state.key) {
    restoreVizPanelState(body, snapshot.body);
    kept.body = body;
  }

  if (conditionalRendering && conditionalRendering.state.key === snapshot.conditionalRendering?.state.key) {
    kept.conditionalRendering = conditionalRendering;
  }

  const state = sceneUtils.cloneSceneObjectState(snapshot, kept);
  return { ...getRemovedKeys(layoutItem.state, state), ...state };
}

function restoreVizPanelState(panel: VizPanel, snapshot: VizPanel) {
  const { menu } = panel.state;
  const state = sceneUtils.cloneSceneObjectState(snapshot.state, menu ? { menu } : undefined);
  shareData(snapshot.state.$data, state.$data);

  panel.setState({ ...getRemovedKeys(panel.state, state), ...state });

  const plugin = panel.getPlugin();
  if (plugin && plugin.meta.id !== state.pluginId) {
    panel.changePluginType(state.pluginId, state.options, state.fieldConfig);
  }
}

function shareData(source: SceneDataProvider | undefined, target: SceneDataProvider | undefined) {
  while (source && target) {
    if (target.state.data) {
      target.setState({ data: source.state.data });
    }
    source = source.state.$data;
    target = target.state.$data;
  }
}

function getRemovedKeys(current: SceneObjectState, next: SceneObjectState) {
  return Object.fromEntries(
    Object.keys(current)
      .filter((key) => !(key in next))
      .map((key) => [key, undefined])
  );
}

function undoEditActions(actions: DashboardEditActionEventPayload[]) {
  [...actions].reverse().forEach((action) => action.undo());
}

function isInConditionalRendering(object: SceneObject) {
  for (let current: SceneObject | undefined = object; current; current = current.parent) {
    if (current instanceof ConditionalRenderingGroup) {
      return true;
    }
  }
  return false;
}

export function buildPanelEditScene(panel: VizPanel, isNewPanel = false): PanelEditor {
  const useQueryExperienceNext = getFeatureFlagClient().getBooleanValue(FlagKeys.QueryEditorNext, true);

  return new PanelEditor({
    useQueryExperienceNext,
    isInitializing: true,
    panelRef: panel.getRef(),
    isNewPanel,
  });
}
