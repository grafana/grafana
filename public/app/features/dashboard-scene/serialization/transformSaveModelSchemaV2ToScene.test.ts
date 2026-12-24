import { cloneDeep } from 'lodash';

import { config } from '@grafana/runtime';
import { FlagKeys } from '@grafana/runtime/internal';
import {
  behaviors,
  ConstantVariable,
  CustomVariable,
  DataSourceVariable,
  IntervalVariable,
  QueryVariable,
  TextBoxVariable,
  sceneGraph,
  GroupByVariable,
  AdHocFiltersVariable,
  type SceneDataTransformer,
  type SceneGridItem,
  SwitchVariable,
  ScopesVariable,
} from '@grafana/scenes';
import { VariableRefresh } from '@grafana/schema';
import {
  type AdhocVariableKind,
  type ConstantVariableKind,
  type CustomVariableKind,
  type Spec as DashboardV2Spec,
  type DatasourceVariableKind,
  defaultDataQueryKind,
  type GridLayoutItemSpec,
  type GridLayoutSpec,
  type IntervalVariableKind,
  type QueryVariableKind,
  type SwitchVariableKind,
  type TextVariableKind,
  type VariableKind,
} from '@grafana/schema/apis/dashboard.grafana.app/v2';
import { handyTestingSchema } from '@grafana/schema/apis/dashboard.grafana.app/v2/examples';
import { setTestFlags } from '@grafana/test-utils/unstable';
import { AnnoKeyDashboardIsSnapshot } from 'app/features/apiserver/types';
import { type DashboardWithAccessInfo, type DashboardWithLoadInfo } from 'app/features/dashboard/api/types';
import { MIXED_DATASOURCE_NAME } from 'app/plugins/datasource/mixed/MixedDataSource';
import { DashboardRoutes } from 'app/types/dashboard';

import { type DashboardAnnotationsDataLayer } from '../scene/DashboardAnnotationsDataLayer';
import { DashboardDataLayerSet } from '../scene/DashboardDataLayerSet';
import { type AutoGridItem } from '../scene/layout-auto-grid/AutoGridItem';
import { type AutoGridLayoutManager } from '../scene/layout-auto-grid/AutoGridLayoutManager';
import { type DashboardGridItem } from '../scene/layout-default/DashboardGridItem';
import { type DefaultGridLayoutManager } from '../scene/layout-default/DefaultGridLayoutManager';
import { type RowsLayoutManager } from '../scene/layout-rows/RowsLayoutManager';
import { type TabsLayoutManager } from '../scene/layout-tabs/TabsLayoutManager';
import { type DashboardLayoutManager } from '../scene/types/DashboardLayoutManager';
import { dashboardSceneGraph } from '../utils/dashboardSceneGraph';
import { getQueryRunnerFor } from '../utils/getQueryRunnerFor';
import { resolveMultiValueOperatorsOnActivate } from '../utils/resolveMultiValueOperatorsOnActivate';
import { validateVariable, validateVizPanel } from '../v2schema/test-helpers';

import { SnapshotVariable } from './custom-variables/SnapshotVariable';
import {
  getLibraryPanelElement,
  getPanelElement,
  transformSaveModelSchemaV2ToScene,
  withUniqueElementIds,
} from './transformSaveModelSchemaV2ToScene';
import { transformSceneToSaveModelSchemaV2 } from './transformSceneToSaveModelSchemaV2';
import { transformCursorSynctoEnum } from './transformToV2TypesUtils';

export const defaultDashboard: DashboardWithAccessInfo<DashboardV2Spec> = {
  kind: 'DashboardWithAccessInfo',
  metadata: {
    name: 'dashboard-uid',
    namespace: 'default',
    labels: {},
    generation: 123,
    resourceVersion: '123',
    creationTimestamp: 'creationTs',
    annotations: {
      'grafana.app/createdBy': 'user:createBy',
      'grafana.app/folder': 'folder-uid',
      'grafana.app/updatedBy': 'user:updatedBy',
      'grafana.app/updatedTimestamp': 'updatedTs',
    },
  },
  spec: handyTestingSchema,
  access: {
    url: '/d/abc',
    slug: 'what-a-dashboard',
  },
  apiVersion: 'v2',
};

jest.mock('@grafana/runtime', () => ({
  ...jest.requireActual('@grafana/runtime'),
  getDataSourceInstanceSettings: jest.fn().mockResolvedValue(undefined),
}));

describe('transformSaveModelSchemaV2ToScene', () => {
  it('should merge a default GroupByVariable into the default adhoc variable on the same datasource', () => {
    const scene = transformSaveModelSchemaV2ToScene(defaultDashboard, {
      uid: 'dashboard-uid',
      route: DashboardRoutes.Normal,
      defaultVariables: [
        {
          kind: 'AdhocVariable',
          group: 'prometheus',
          datasource: { name: 'prom' },
          spec: {
            name: 'defaultFilter',
            baseFilters: [],
            filters: [],
            defaultKeys: [],
            hide: 'dontHide',
            skipUrlSync: false,
            allowCustomValue: true,
          },
        },
        {
          kind: 'GroupByVariable',
          group: 'prometheus',
          datasource: { name: 'prom' },
          spec: {
            name: 'defaultGroupBy',
            current: { text: ['job'], value: ['job'] },
            options: [],
            multi: true,
            hide: 'dontHide',
            skipUrlSync: false,
          },
        },
      ],
    });

    const variables = scene.state.$variables!.state.variables;
    const filter = variables.find((v) => v.state.name === 'defaultFilter') as AdHocFiltersVariable;
    expect(filter.state.enableGroupBy).toBe(true);
    expect(filter.state.filters).toEqual([expect.objectContaining({ key: 'job', operator: 'groupBy' })]);
    expect(variables.find((v) => v.state.name === 'defaultGroupBy')).toBeUndefined();
  });

  it('should initialize the DashboardScene with the model state', () => {
    const scene = transformSaveModelSchemaV2ToScene(defaultDashboard);
    const dashboardControls = scene.state.controls!;
    const dash = defaultDashboard.spec;

    expect(scene.state.uid).toEqual(defaultDashboard.metadata.name);
    expect(scene.state.title).toEqual(dash.title);
    expect(scene.state.description).toEqual(dash.description);
    expect(scene.state.editable).toEqual(dash.editable);
    expect(scene.state.preload).toEqual(false);
    expect(scene.state.version).toEqual(123);
    expect(scene.state.tags).toEqual(dash.tags);

    const liveNow = scene.state.$behaviors?.find((b) => b instanceof behaviors.LiveNowTimer);
    expect(liveNow?.state.enabled).toEqual(dash.liveNow);

    const cursorSync = scene.state.$behaviors?.find((b) => b instanceof behaviors.CursorSync);
    expect(transformCursorSynctoEnum(cursorSync?.state.sync)).toEqual(dash.cursorSync);

    // Dashboard links
    expect(scene.state.links).toHaveLength(dash.links.length);
    expect(scene.state.links![0].title).toBe(dash.links[0].title);

    // Time settings
    const time = dash.timeSettings;
    const refreshPicker = dashboardSceneGraph.getRefreshPicker(scene)!;
    const timeRange = sceneGraph.getTimeRange(scene)!;

    // Time settings
    expect(refreshPicker.state.refresh).toEqual(time.autoRefresh);
    expect(refreshPicker.state.intervals).toEqual(time.autoRefreshIntervals);
    expect(timeRange?.state.fiscalYearStartMonth).toEqual(dash.timeSettings.fiscalYearStartMonth);
    expect(timeRange?.state.value.raw).toEqual({ from: dash.timeSettings.from, to: dash.timeSettings.to });
    expect(dashboardControls.state.hideTimeControls).toEqual(dash.timeSettings.hideTimepicker);
    expect(timeRange?.state.UNSAFE_nowDelay).toEqual(dash.timeSettings.nowDelay);
    expect(timeRange?.state.timeZone).toEqual(dash.timeSettings.timezone);
    expect(timeRange?.state.weekStart).toEqual(dash.timeSettings.weekStart);
    expect(dashboardControls).toBeDefined();
    expect(dashboardControls.state.refreshPicker.state.intervals).toEqual(time.autoRefreshIntervals);
    expect(dashboardControls.state.hideTimeControls).toBe(time.hideTimepicker);
    expect(dashboardControls.state.hideControlsInKiosk).toBeUndefined();
    expect(dashboardControls.state.timePicker.state.quickRanges).toEqual(dash.timeSettings.quickRanges);

    // Variables
    const variables = scene.state?.$variables;
    // The GroupByVariable is migrated away on load; there is no adhoc variable on its datasource to merge into.
    expect(variables?.state.variables).toHaveLength(dash.variables.length - 1);
    expect(variables?.state.variables.find((v) => v instanceof GroupByVariable)).toBeUndefined();

    validateVariable({
      sceneVariable: variables?.state.variables[0],
      variableKind: dash.variables[0] as QueryVariableKind,
      scene: scene,
      dashSpec: dash,
      sceneVariableClass: QueryVariable,
      index: 0,
    });
    validateVariable({
      sceneVariable: variables?.state.variables[1],
      variableKind: dash.variables[1] as CustomVariableKind,
      scene: scene,
      dashSpec: dash,
      sceneVariableClass: CustomVariable,
      index: 1,
    });
    validateVariable({
      sceneVariable: variables?.state.variables[2],
      variableKind: dash.variables[2] as DatasourceVariableKind,
      scene: scene,
      dashSpec: dash,
      sceneVariableClass: DataSourceVariable,
      index: 2,
    });
    validateVariable({
      sceneVariable: variables?.state.variables[3],
      variableKind: dash.variables[3] as ConstantVariableKind,
      scene: scene,
      dashSpec: dash,
      sceneVariableClass: ConstantVariable,
      index: 3,
    });
    validateVariable({
      sceneVariable: variables?.state.variables[4],
      variableKind: dash.variables[4] as IntervalVariableKind,
      scene: scene,
      dashSpec: dash,
      sceneVariableClass: IntervalVariable,
      index: 4,
    });
    validateVariable({
      sceneVariable: variables?.state.variables[5],
      variableKind: dash.variables[5] as TextVariableKind,
      scene: scene,
      dashSpec: dash,
      sceneVariableClass: TextBoxVariable,
      index: 5,
    });
    validateVariable({
      sceneVariable: variables?.state.variables[6],
      variableKind: dash.variables[7] as AdhocVariableKind,
      scene: scene,
      dashSpec: dash,
      sceneVariableClass: AdHocFiltersVariable,
      index: 7,
    });
    validateVariable({
      sceneVariable: variables?.state.variables[7],
      variableKind: dash.variables[8] as SwitchVariableKind,
      scene: scene,
      dashSpec: dash,
      sceneVariableClass: SwitchVariable,
      index: 8,
    });

    // Annotations
    expect(scene.state.$data).toBeInstanceOf(DashboardDataLayerSet);
    const dataLayers = scene.state.$data as DashboardDataLayerSet;
    expect(dataLayers.state.annotationLayers).toHaveLength(dash.annotations.length);
    expect(dataLayers.state.annotationLayers[0].state.name).toBe(dash.annotations[0].spec.name);
    expect(dataLayers.state.annotationLayers[0].state.isEnabled).toBe(dash.annotations[0].spec.enable);
    expect(dataLayers.state.annotationLayers[0].state.isHidden).toBe(dash.annotations[0].spec.hide);

    // Enabled
    expect(dataLayers.state.annotationLayers[1].state.name).toBe(dash.annotations[1].spec.name);
    expect(dataLayers.state.annotationLayers[1].state.isEnabled).toBe(dash.annotations[1].spec.enable);
    expect(dataLayers.state.annotationLayers[1].state.isHidden).toBe(dash.annotations[1].spec.hide);

    // Disabled
    expect(dataLayers.state.annotationLayers[2].state.name).toBe(dash.annotations[2].spec.name);
    expect(dataLayers.state.annotationLayers[2].state.isEnabled).toBe(dash.annotations[2].spec.enable);
    expect(dataLayers.state.annotationLayers[2].state.isHidden).toBe(dash.annotations[2].spec.hide);

    // Hidden
    expect(dataLayers.state.annotationLayers[3].state.name).toBe(dash.annotations[3].spec.name);
    expect(dataLayers.state.annotationLayers[3].state.isEnabled).toBe(dash.annotations[3].spec.enable);
    expect(dataLayers.state.annotationLayers[3].state.isHidden).toBe(dash.annotations[3].spec.hide);

    // VizPanel
    const vizPanels = (scene.state.body as DashboardLayoutManager).getVizPanels();
    expect(vizPanels).toHaveLength(2);

    // Layout
    const layout = scene.state.body as DefaultGridLayoutManager;

    // Panel
    const panel = getPanelElement(dash, 'panel-1')!;
    expect(layout.state.grid.state.children.length).toBe(2);
    expect(layout.state.grid.state.children[0].state.key).toBe(`grid-item-${panel.spec.id}`);
    const gridLayoutItemSpec = (dash.layout.spec as GridLayoutSpec).items[0].spec as GridLayoutItemSpec;
    // panel-1 repeats with no direction, which is horizontal, so it spans the full row
    expect(layout.state.grid.state.children[0].state.width).toBe(24);
    expect((layout.state.grid.state.children[0] as DashboardGridItem).state.repeatDirection).toBeUndefined();
    expect(layout.state.grid.state.children[0].state.height).toBe(gridLayoutItemSpec.height);
    expect(layout.state.grid.state.children[0].state.x).toBe(gridLayoutItemSpec.x);
    expect(layout.state.grid.state.children[0].state.y).toBe(gridLayoutItemSpec.y);
    const vizPanel = vizPanels.find((p) => p.state.key === 'panel-1')!;
    validateVizPanel(vizPanel, dash);

    // Library Panel
    const libraryPanel = getLibraryPanelElement(dash, 'panel-2')!;
    expect(layout.state.grid.state.children[1].state.key).toBe(`grid-item-${libraryPanel.spec.id}`);
    const libraryGridLayoutItemSpec = (dash.layout.spec as GridLayoutSpec).items[1].spec as GridLayoutItemSpec;
    expect(layout.state.grid.state.children[1].state.width).toBe(libraryGridLayoutItemSpec.width);
    expect(layout.state.grid.state.children[1].state.height).toBe(libraryGridLayoutItemSpec.height);
    expect(layout.state.grid.state.children[1].state.x).toBe(libraryGridLayoutItemSpec.x);
    expect(layout.state.grid.state.children[1].state.y).toBe(libraryGridLayoutItemSpec.y);
    const vizLibraryPanel = vizPanels.find((p) => p.state.key === 'panel-2')!;
    validateVizPanel(vizLibraryPanel, dash);

    // Transformations
    const panelWithTransformations = vizPanels.find((p) => p.state.key === 'panel-1')!;
    const expectedTransformation = getPanelElement(dash, 'panel-1')!.spec.data.spec.transformations[0];
    expect((panelWithTransformations.state.$data as SceneDataTransformer)?.state.transformations[0]).toEqual({
      id: expectedTransformation.group,
      ...expectedTransformation.spec,
      topic: undefined,
    });
  });

  it('loads a dashboard whose v2 save stored links as null', () => {
    // A dashboard saved at v2 with the list left out of the body is stored with null (#136859)
    const dashboard = cloneDeep(defaultDashboard);
    Object.assign(dashboard.spec, { links: null });

    const scene = transformSaveModelSchemaV2ToScene(dashboard);

    expect(scene.state.links).toEqual([]);
  });

  it('loads the questions saved on the dashboard', () => {
    const prompts = [{ text: 'What stands out on this dashboard?' }];
    const scene = transformSaveModelSchemaV2ToScene({
      ...defaultDashboard,
      spec: { ...defaultDashboard.spec, prompts },
    });

    expect(scene.state.questions).toEqual(prompts);
  });

  it('should set panel ds if it is mixed DS', () => {
    const dashboard = cloneDeep(defaultDashboard);
    getPanelElement(dashboard.spec, 'panel-1')?.spec.data.spec.queries.push({
      kind: 'PanelQuery',
      spec: {
        refId: 'A',
        hidden: false,
        query: {
          kind: 'DataQuery',
          version: defaultDataQueryKind().version,
          group: 'graphite',
          datasource: {
            name: 'datasource1',
          },
          spec: {
            expr: 'test-query',
          },
        },
      },
    });

    const scene = transformSaveModelSchemaV2ToScene(dashboard);

    const vizPanels = (scene.state.body as DashboardLayoutManager).getVizPanels();
    expect(vizPanels.length).toBe(2);
    expect(getQueryRunnerFor(vizPanels[0])?.state.datasource?.type).toBe('mixed');
    expect(getQueryRunnerFor(vizPanels[0])?.state.datasource?.uid).toBe(MIXED_DATASOURCE_NAME);
  });

  it('should set ds if it is not mixed DS', () => {
    const dashboard = cloneDeep(defaultDashboard);
    getPanelElement(dashboard.spec, 'panel-1')?.spec.data.spec.queries.push({
      kind: 'PanelQuery',
      spec: {
        refId: 'A',
        hidden: false,
        query: {
          kind: 'DataQuery',
          version: defaultDataQueryKind().version,
          group: 'prometheus',
          datasource: {
            name: 'datasource1',
          },
          spec: {
            expr: 'test-query',
          },
        },
      },
    });

    const scene = transformSaveModelSchemaV2ToScene(dashboard);

    const vizPanels = (scene.state.body as DashboardLayoutManager).getVizPanels();
    expect(vizPanels.length).toBe(2);
    expect(getQueryRunnerFor(vizPanels[0])?.state.queries[0].datasource).toEqual({
      type: 'prometheus',
      uid: 'datasource1',
    });
  });

  it('should set panel ds as mixed if no panels have ds defined', () => {
    const dashboard = cloneDeep(defaultDashboard);

    getPanelElement(dashboard.spec, 'panel-1')?.spec.data.spec.queries.push({
      kind: 'PanelQuery',
      spec: {
        refId: 'A',
        hidden: false,
        query: {
          kind: 'DataQuery',
          version: defaultDataQueryKind().version,
          group: 'prometheus',
          datasource: {
            name: 'abc123',
          },
          spec: {
            expr: 'test-query',
          },
        },
      },
    });

    const scene = transformSaveModelSchemaV2ToScene(dashboard);

    const vizPanels = (scene.state.body as DashboardLayoutManager).getVizPanels();
    expect(vizPanels.length).toBe(2);
    expect(getQueryRunnerFor(vizPanels[0])?.state.datasource?.type).toBe('mixed');
    expect(getQueryRunnerFor(vizPanels[0])?.state.datasource?.uid).toBe(MIXED_DATASOURCE_NAME);
  });

  it('does not add a repeat direction when an unchanged dashboard is saved', () => {
    const scene = transformSaveModelSchemaV2ToScene(defaultDashboard);
    const changes = scene.serializer.getDashboardChangesFromScene(scene, {});

    const directionDiffs = (changes.diffs.layout ?? []).filter((diff) => diff.path.includes('direction'));
    expect(directionDiffs).toEqual([]);
  });

  describe('interval variables', () => {
    it('should handle $___auto value', () => {
      const dashboard = cloneDeep(defaultDashboard);
      const intervalVar = dashboard.spec.variables.find((v) => v.kind === 'IntervalVariable') as IntervalVariableKind;
      intervalVar.spec.current.value = '$__auto';
      intervalVar.spec.auto = true;

      const scene = transformSaveModelSchemaV2ToScene(dashboard);
      const variable = scene.state.$variables?.getByName('intervalVar') as IntervalVariable;

      expect(variable.state.value).toBe('$__auto');
    });
  });

  describe('default variables', () => {
    const predefinedVariable = (name: string): VariableKind =>
      // eslint-disable-next-line @typescript-eslint/consistent-type-assertions
      ({
        kind: 'CustomVariable',
        spec: {
          name,
          current: { text: 'a', value: 'a' },
          query: 'a,b,c',
          origin: { type: 'global' },
        },
      }) as unknown as VariableKind;

    it('should inject default variables ahead of dashboard variables', () => {
      const dashboard = cloneDeep(defaultDashboard);

      const scene = transformSaveModelSchemaV2ToScene(dashboard, {
        uid: 'dashboard-uid',
        route: DashboardRoutes.Normal,
        defaultVariables: [predefinedVariable('injectedVar')],
      });

      const variables = scene.state.$variables?.state.variables!;
      expect(variables[0].state.name).toBe('injectedVar');
      expect(variables[0].state.origin).toMatchObject({ type: 'global' });
      // Dashboard-local variables are still present after the injected ones.
      expect(variables.some((v) => v.state.name === 'queryVar')).toBe(true);
    });

    it('should drop default variables shadowed by a dashboard variable of the same name', () => {
      const dashboard = cloneDeep(defaultDashboard);

      const scene = transformSaveModelSchemaV2ToScene(dashboard, {
        uid: 'dashboard-uid',
        route: DashboardRoutes.Normal,
        defaultVariables: [predefinedVariable('customVar')],
      });

      const matching = scene.state.$variables?.state.variables.filter((v) => v.state.name === 'customVar')!;
      expect(matching).toHaveLength(1);
      // The dashboard-local variable wins, so no origin is set.
      expect(matching[0].state.origin).toBeUndefined();
    });
  });

  describe('scopes variable', () => {
    afterEach(() => {
      setTestFlags({});
    });

    it('adds a ScopesVariable when the scopeFilters flag is on', () => {
      setTestFlags({ [FlagKeys.ScopeFilters]: true });

      const scene = transformSaveModelSchemaV2ToScene(cloneDeep(defaultDashboard));

      const variables = scene.state.$variables?.state.variables ?? [];
      expect(variables.some((v) => v instanceof ScopesVariable)).toBe(true);
    });

    it('does not add a ScopesVariable when the scopeFilters flag is off', () => {
      setTestFlags({ [FlagKeys.ScopeFilters]: false });

      const scene = transformSaveModelSchemaV2ToScene(cloneDeep(defaultDashboard));

      const variables = scene.state.$variables?.state.variables ?? [];
      expect(variables.some((v) => v instanceof ScopesVariable)).toBe(false);
    });

    it('does not add a ScopesVariable for public dashboards', () => {
      setTestFlags({ [FlagKeys.ScopeFilters]: true });
      const originalToken = config.publicDashboardAccessToken;
      config.publicDashboardAccessToken = 'test-public-token';
      try {
        const scene = transformSaveModelSchemaV2ToScene(cloneDeep(defaultDashboard));

        const variables = scene.state.$variables?.state.variables ?? [];
        expect(variables.some((v) => v instanceof ScopesVariable)).toBe(false);
      } finally {
        config.publicDashboardAccessToken = originalToken;
      }
    });
  });

  describe('query variables in public dashboard mode', () => {
    it('forces refresh to never when publicDashboardAccessToken is set, regardless of spec refresh', () => {
      const originalToken = config.publicDashboardAccessToken;
      config.publicDashboardAccessToken = 'test-public-token';
      try {
        const dashboard = cloneDeep(defaultDashboard);
        const queryVar = dashboard.spec.variables.find((v) => v.kind === 'QueryVariable') as QueryVariableKind;
        queryVar.spec.refresh = 'onDashboardLoad';

        const scene = transformSaveModelSchemaV2ToScene(dashboard);
        const variable = scene.state.$variables?.getByName('queryVar') as QueryVariable;

        expect(variable.state.refresh).toBe(VariableRefresh.never);
      } finally {
        config.publicDashboardAccessToken = originalToken;
      }
    });

    it('honors the spec refresh value when not in public dashboard mode', () => {
      const originalToken = config.publicDashboardAccessToken;
      config.publicDashboardAccessToken = '';
      try {
        const dashboard = cloneDeep(defaultDashboard);
        const queryVar = dashboard.spec.variables.find((v) => v.kind === 'QueryVariable') as QueryVariableKind;
        queryVar.spec.refresh = 'onDashboardLoad';

        const scene = transformSaveModelSchemaV2ToScene(dashboard);
        const variable = scene.state.$variables?.getByName('queryVar') as QueryVariable;

        expect(variable.state.refresh).toBe(VariableRefresh.onDashboardLoad);
      } finally {
        config.publicDashboardAccessToken = originalToken;
      }
    });
  });

  describe('adhoc variables', () => {
    it('should resolve supportsMultiValueOperators when the variable activates', () => {
      const scene = transformSaveModelSchemaV2ToScene(cloneDeep(defaultDashboard));

      const adhocVariable = scene.state.$variables?.getByName('adhocVar') as AdHocFiltersVariable;
      expect(adhocVariable.state.$behaviors).toContain(resolveMultiValueOperatorsOnActivate);
    });

    it('should convert empty defaultKeys array to undefined', () => {
      const dashboard = cloneDeep(defaultDashboard);
      const adhocVar = dashboard.spec.variables.find((v) => v.kind === 'AdhocVariable') as AdhocVariableKind;
      adhocVar.spec.defaultKeys = [];

      const scene = transformSaveModelSchemaV2ToScene(dashboard);

      const adhocVariable = scene.state.$variables?.getByName('adhocVar') as AdHocFiltersVariable;
      expect(adhocVariable).toBeInstanceOf(AdHocFiltersVariable);

      expect(adhocVariable.state.defaultKeys).toBeUndefined();
    });

    it('should preserve non-empty defaultKeys array', () => {
      const dashboard = cloneDeep(defaultDashboard);

      const adhocVar = dashboard.spec.variables.find((v) => v.kind === 'AdhocVariable') as AdhocVariableKind;
      expect(adhocVar.spec.defaultKeys.length).toBeGreaterThan(0);

      const scene = transformSaveModelSchemaV2ToScene(dashboard);

      const adhocVariable = scene.state.$variables?.getByName('adhocVar') as AdHocFiltersVariable;
      expect(adhocVariable).toBeInstanceOf(AdHocFiltersVariable);

      expect(adhocVariable.state.defaultKeys).toEqual(adhocVar.spec.defaultKeys);
    });

    it('should set enableGroupBy to true when enableGroupBy is true', () => {
      const dashboard = cloneDeep(defaultDashboard);
      const adhocVar = dashboard.spec.variables.find((v) => v.kind === 'AdhocVariable') as AdhocVariableKind;
      adhocVar.spec.enableGroupBy = true;

      const scene = transformSaveModelSchemaV2ToScene(dashboard);

      const adhocVariable = scene.state.$variables?.getByName('adhocVar') as AdHocFiltersVariable;
      expect(adhocVariable).toBeInstanceOf(AdHocFiltersVariable);
      expect(adhocVariable.state.enableGroupBy).toBe(true);
    });

    it('should set enableGroupBy to false when enableGroupBy is false', () => {
      const dashboard = cloneDeep(defaultDashboard);
      const adhocVar = dashboard.spec.variables.find((v) => v.kind === 'AdhocVariable') as AdhocVariableKind;
      adhocVar.spec.enableGroupBy = false;

      const scene = transformSaveModelSchemaV2ToScene(dashboard);

      const adhocVariable = scene.state.$variables?.getByName('adhocVar') as AdHocFiltersVariable;
      expect(adhocVariable).toBeInstanceOf(AdHocFiltersVariable);
      expect(adhocVariable.state.enableGroupBy).toBe(false);
    });

    it('should default enableGroupBy to false when enableGroupBy is not set', () => {
      const dashboard = cloneDeep(defaultDashboard);
      const scene = transformSaveModelSchemaV2ToScene(dashboard);

      const adhocVariable = scene.state.$variables?.getByName('adhocVar') as AdHocFiltersVariable;
      expect(adhocVariable).toBeInstanceOf(AdHocFiltersVariable);
      expect(adhocVariable.state.enableGroupBy).toBe(false);
    });
  });

  describe('When creating a snapshot dashboard scene', () => {
    it('should initialize a dashboard scene with SnapshotVariables', () => {
      const snapshot: DashboardWithAccessInfo<DashboardV2Spec> = {
        ...defaultDashboard,
        metadata: {
          ...defaultDashboard.metadata,
          annotations: {
            ...defaultDashboard.metadata.annotations,
            [AnnoKeyDashboardIsSnapshot]: 'true',
          },
        },
      };

      const scene = transformSaveModelSchemaV2ToScene(snapshot);

      // check variables were converted to snapshot variables
      expect(scene.state.$variables?.state.variables).toHaveLength(9);
      expect(scene.state.$variables?.getByName('customVar')).toBeInstanceOf(SnapshotVariable);
      expect(scene.state.$variables?.getByName('adhocVar')).toBeInstanceOf(AdHocFiltersVariable);
      expect(scene.state.$variables?.getByName('intervalVar')).toBeInstanceOf(SnapshotVariable);
      // custom snapshot
      const customSnapshot = scene.state.$variables?.getByName('customVar') as SnapshotVariable;
      expect(customSnapshot.state.value).toBe('option1');
      expect(customSnapshot.state.text).toBe('option1');
      expect(customSnapshot.state.isReadOnly).toBe(true);
      // adhoc snapshot
      const adhocSnapshot = scene.state.$variables?.getByName('adhocVar') as AdHocFiltersVariable;
      const adhocVariable = snapshot.spec.variables[7] as AdhocVariableKind;
      expect(adhocSnapshot.state.filters).toEqual(adhocVariable.spec.filters);
      expect(adhocSnapshot.state.readOnly).toBe(true);
      // interval snapshot
      const intervalSnapshot = scene.state.$variables?.getByName('intervalVar') as SnapshotVariable;
      expect(intervalSnapshot.state.value).toBe('1m');
      expect(intervalSnapshot.state.text).toBe('1m');
      expect(intervalSnapshot.state.isReadOnly).toBe(true);
    });

    it('should not create annotation data layers for snapshots', () => {
      // Snapshots embed annotation results in the per-panel snapshot query data, so annotation
      // layers must not be created — they would fire live annotation queries (e.g. the authorized
      // /api/annotations endpoint, which returns 401 for snapshots).
      const snapshot: DashboardWithAccessInfo<DashboardV2Spec> = {
        ...defaultDashboard,
        metadata: {
          ...defaultDashboard.metadata,
          annotations: {
            ...defaultDashboard.metadata.annotations,
            [AnnoKeyDashboardIsSnapshot]: 'true',
          },
        },
      };

      const scene = transformSaveModelSchemaV2ToScene(snapshot);

      expect(scene.state.$data).toBeInstanceOf(DashboardDataLayerSet);
      const dataLayers = scene.state.$data as DashboardDataLayerSet;
      expect(dataLayers.state.annotationLayers).toHaveLength(0);
    });

    it('should resolve supportsMultiValueOperators for adhoc variables when they activate', () => {
      const snapshot: DashboardWithAccessInfo<DashboardV2Spec> = {
        ...defaultDashboard,
        metadata: {
          ...defaultDashboard.metadata,
          annotations: {
            ...defaultDashboard.metadata.annotations,
            [AnnoKeyDashboardIsSnapshot]: 'true',
          },
        },
      };

      const scene = transformSaveModelSchemaV2ToScene(snapshot);

      const adhocVariable = scene.state.$variables?.getByName('adhocVar') as AdHocFiltersVariable;
      expect(adhocVariable.state.$behaviors).toContain(resolveMultiValueOperatorsOnActivate);
    });

    it('should convert empty defaultKeys array to undefined for adhoc variables', () => {
      const snapshot: DashboardWithAccessInfo<DashboardV2Spec> = cloneDeep({
        ...defaultDashboard,
        metadata: {
          ...defaultDashboard.metadata,
          annotations: {
            ...defaultDashboard.metadata.annotations,
            [AnnoKeyDashboardIsSnapshot]: 'true',
          },
        },
      });

      const adhocVar = snapshot.spec.variables.find((v) => v.kind === 'AdhocVariable') as AdhocVariableKind;
      adhocVar.spec.defaultKeys = [];

      const scene = transformSaveModelSchemaV2ToScene(snapshot);

      const adhocVariable = scene.state.$variables?.getByName('adhocVar') as AdHocFiltersVariable;
      expect(adhocVariable).toBeInstanceOf(AdHocFiltersVariable);

      expect(adhocVariable.state.defaultKeys).toBeUndefined();
    });
  });

  describe('when the perPanelNonApplicableDrilldowns flag is on', () => {
    beforeEach(() => {
      setTestFlags({ perPanelNonApplicableDrilldowns: true });
    });

    afterEach(() => {
      setTestFlags({});
    });

    // The standalone GroupByVariable in defaultDashboard is migrated away on load, so only the adhoc variable is checked
    it('should enable applicability on adhoc variables', () => {
      const scene = transformSaveModelSchemaV2ToScene(defaultDashboard);
      const variables = scene.state.$variables?.state.variables ?? [];

      const adhocVariable = variables.find((v) => v instanceof AdHocFiltersVariable);

      expect(adhocVariable?.state).toMatchObject({ applicabilityEnabled: true });
    });

    it('should enable applicability on adhoc variables in snapshots', () => {
      const snapshot: DashboardWithAccessInfo<DashboardV2Spec> = {
        ...defaultDashboard,
        metadata: {
          ...defaultDashboard.metadata,
          annotations: {
            ...defaultDashboard.metadata.annotations,
            [AnnoKeyDashboardIsSnapshot]: 'true',
          },
        },
      };

      const scene = transformSaveModelSchemaV2ToScene(snapshot);

      expect(scene.state.$variables?.getByName('adhocVar')?.state).toMatchObject({ applicabilityEnabled: true });
    });
  });

  describe('meta', () => {
    describe('initializes meta based on k8s resource', () => {
      it('handles undefined access values', () => {
        const scene = transformSaveModelSchemaV2ToScene(defaultDashboard);
        // when access metadata undefined
        expect(scene.state.meta.canShare).toBe(true);
        expect(scene.state.meta.canSave).toBe(true);
        expect(scene.state.meta.canStar).toBe(true);
        expect(scene.state.meta.canEdit).toBe(true);
        expect(scene.state.meta.canDelete).toBe(true);
        expect(scene.state.meta.canAdmin).toBe(true);
        expect(scene.state.meta.annotationsPermissions).toBe(undefined);

        expect(scene.state.meta.url).toBe('/d/abc');
        expect(scene.state.meta.slug).toBe('what-a-dashboard');
        expect(scene.state.meta.created).toBe('creationTs');
        expect(scene.state.meta.createdBy).toBe('user:createBy');
        expect(scene.state.meta.updated).toBe('updatedTs');
        expect(scene.state.meta.updatedBy).toBe('user:updatedBy');
        expect(scene.state.meta.folderUid).toBe('folder-uid');
        expect(scene.state.meta.version).toBe(123);
      });

      it('carries libraryPanelRepeatUnresolved through from the DTO', () => {
        expect(transformSaveModelSchemaV2ToScene(defaultDashboard).state.meta.libraryPanelRepeatUnresolved).toBe(
          undefined
        );

        const resolved: DashboardWithLoadInfo<DashboardV2Spec> = {
          ...defaultDashboard,
          libraryPanelRepeatUnresolved: true,
        };
        expect(transformSaveModelSchemaV2ToScene(resolved).state.meta.libraryPanelRepeatUnresolved).toBe(true);
      });

      it('handles access metadata values', () => {
        const dashboard: DashboardWithAccessInfo<DashboardV2Spec> = {
          ...defaultDashboard,
          access: {
            canSave: false,
            canEdit: false,
            canDelete: false,
            canShare: false,
            canStar: false,
            canAdmin: false,
            annotationsPermissions: {
              dashboard: {
                canAdd: false,
                canEdit: false,
                canDelete: false,
              },
            },
          },
        };
        const scene = transformSaveModelSchemaV2ToScene(dashboard);

        expect(scene.state.meta.canShare).toBe(false);
        expect(scene.state.meta.canSave).toBe(false);
        expect(scene.state.meta.canStar).toBe(false);
        expect(scene.state.meta.canEdit).toBe(false);
        expect(scene.state.meta.canDelete).toBe(false);
        expect(scene.state.meta.canAdmin).toBe(false);
        expect(scene.state.meta.annotationsPermissions).toEqual(dashboard.access.annotationsPermissions);
        expect(scene.state.meta.version).toBe(123);
      });
    });

    describe.each([false, undefined])('Read-only dashboard with editable=%s', (editable) => {
      let dashboard: DashboardWithAccessInfo<DashboardV2Spec>;

      beforeEach(() => {
        dashboard = {
          ...cloneDeep(defaultDashboard),
          spec: {
            ...defaultDashboard.spec,
            editable,
          },
        };
      });
      it('Should set meta canEdit and canSave to false', () => {
        const scene = transformSaveModelSchemaV2ToScene(dashboard);
        expect(scene.state.meta.canMakeEditable).toBe(true);

        expect(scene.state.meta.canSave).toBe(false);
        expect(scene.state.meta.canEdit).toBe(false);
        expect(scene.state.meta.canDelete).toBe(false);
      });

      describe('when does not have save permissions', () => {
        it('Should set meta correct meta', () => {
          dashboard.access.canSave = false;
          const scene = transformSaveModelSchemaV2ToScene(dashboard);
          expect(scene.state.meta.canMakeEditable).toBe(false);

          expect(scene.state.meta.canSave).toBe(false);
          expect(scene.state.meta.canEdit).toBe(false);
          expect(scene.state.meta.canDelete).toBe(false);
        });
      });
    });

    describe('Editable true dashboard', () => {
      let dashboard: DashboardWithAccessInfo<DashboardV2Spec>;

      beforeEach(() => {
        dashboard = {
          ...cloneDeep(defaultDashboard),
          spec: {
            ...defaultDashboard.spec,
            editable: true,
          },
        };
      });
      it('Should set meta canEdit and canSave to false', () => {
        const scene = transformSaveModelSchemaV2ToScene(dashboard);

        expect(scene.state.meta.canMakeEditable).toBe(false);

        expect(scene.state.meta.canSave).toBe(true);
        expect(scene.state.meta.canEdit).toBe(true);
        expect(scene.state.meta.canDelete).toBe(true);
      });
    });
    describe('dynamic dashboard layouts', () => {
      it('should build a dashboard scene with a auto grid layout', () => {
        const dashboard = cloneDeep(defaultDashboard);
        dashboard.spec.layout = {
          kind: 'AutoGridLayout',
          spec: {
            maxColumnCount: 4,
            columnWidthMode: 'custom',
            columnWidth: 100,
            rowHeightMode: 'standard',
            items: [
              {
                kind: 'AutoGridLayoutItem',
                spec: {
                  element: {
                    kind: 'ElementReference',
                    name: 'panel-1',
                  },
                },
              },
            ],
          },
        };
        const scene = transformSaveModelSchemaV2ToScene(dashboard);
        const layoutManager = scene.state.body as AutoGridLayoutManager;
        expect(layoutManager.descriptor.id).toBe('AutoGridLayout');
        expect(layoutManager.state.maxColumnCount).toBe(4);
        expect(layoutManager.state.columnWidth).toBe(100);
        expect(layoutManager.state.rowHeight).toBe('standard');
        expect(layoutManager.state.layout.state.children.length).toBe(1);
        const gridItem = layoutManager.state.layout.state.children[0] as AutoGridItem;
        expect(gridItem.state.body.state.key).toBe('panel-1');
      });

      it('should build a dashboard scene with a tabs layout', () => {
        const dashboard = cloneDeep(defaultDashboard);
        dashboard.spec.layout = {
          kind: 'TabsLayout',
          spec: {
            tabs: [
              {
                kind: 'TabsLayoutTab',
                spec: {
                  title: 'tab1',
                  layout: {
                    kind: 'AutoGridLayout',
                    spec: {
                      maxColumnCount: 4,
                      columnWidthMode: 'standard',
                      rowHeightMode: 'standard',
                      items: [
                        {
                          kind: 'AutoGridLayoutItem',
                          spec: {
                            element: {
                              kind: 'ElementReference',
                              name: 'panel-1',
                            },
                          },
                        },
                      ],
                    },
                  },
                },
              },
            ],
          },
        };
        const scene = transformSaveModelSchemaV2ToScene(dashboard);
        const layoutManager = scene.state.body as TabsLayoutManager;
        expect(layoutManager.descriptor.id).toBe('TabsLayout');
        expect(layoutManager.state.tabs.length).toBe(1);
        expect(layoutManager.state.tabs[0].state.title).toBe('tab1');
        const gridLayoutManager = layoutManager.state.tabs[0].state.layout as AutoGridLayoutManager;
        expect(gridLayoutManager.state.maxColumnCount).toBe(4);
        expect(gridLayoutManager.state.columnWidth).toBe('standard');
        expect(gridLayoutManager.state.rowHeight).toBe('standard');
        expect(gridLayoutManager.state.layout.state.children.length).toBe(1);
        const gridItem = gridLayoutManager.state.layout.state.children[0] as AutoGridItem;
        expect(gridItem.state.body.state.key).toBe('panel-1');
      });

      it('should build a dashboard scene with rows layout', () => {
        const dashboard = cloneDeep(defaultDashboard);
        dashboard.spec.layout = {
          kind: 'RowsLayout',
          spec: {
            rows: [
              {
                kind: 'RowsLayoutRow',
                spec: {
                  title: 'row1',
                  collapse: false,
                  layout: {
                    kind: 'AutoGridLayout',
                    spec: {
                      maxColumnCount: 4,
                      columnWidthMode: 'standard',
                      rowHeightMode: 'standard',
                      items: [
                        {
                          kind: 'AutoGridLayoutItem',
                          spec: {
                            element: {
                              kind: 'ElementReference',
                              name: 'panel-1',
                            },
                          },
                        },
                      ],
                    },
                  },
                },
              },
              {
                kind: 'RowsLayoutRow',
                spec: {
                  title: 'row2',
                  collapse: true,
                  layout: {
                    kind: 'GridLayout',
                    spec: {
                      items: [
                        {
                          kind: 'GridLayoutItem',
                          spec: {
                            y: 0,
                            x: 0,
                            height: 10,
                            width: 10,
                            element: {
                              kind: 'ElementReference',
                              name: 'panel-2',
                            },
                          },
                        },
                      ],
                    },
                  },
                },
              },
            ],
          },
        };
        const scene = transformSaveModelSchemaV2ToScene(dashboard);
        const layoutManager = scene.state.body as RowsLayoutManager;
        expect(layoutManager.descriptor.id).toBe('RowsLayout');
        expect(layoutManager.state.rows.length).toBe(2);
        const row1Manager = layoutManager.state.rows[0].state.layout as AutoGridLayoutManager;
        expect(row1Manager.descriptor.id).toBe('AutoGridLayout');
        expect(row1Manager.state.maxColumnCount).toBe(4);
        expect(row1Manager.state.columnWidth).toBe('standard');
        expect(row1Manager.state.rowHeight).toBe('standard');
        const row1GridItem = row1Manager.state.layout.state.children[0] as AutoGridItem;
        expect(row1GridItem.state.body.state.key).toBe('panel-1');

        const row2Manager = layoutManager.state.rows[1].state.layout as DefaultGridLayoutManager;
        expect(row2Manager.descriptor.id).toBe('GridLayout');
        const row2GridItem = row2Manager.state.grid.state.children[0] as SceneGridItem;
        expect(row2GridItem.state.body!.state.key).toBe('panel-2');
      });
    });
  });

  describe('annotations', () => {
    it('should transform annotation with legacyOptions field', () => {
      // Create a dashboard with an annotation that has options
      const dashboardWithAnnotationOptions: DashboardWithAccessInfo<DashboardV2Spec> = {
        kind: 'DashboardWithAccessInfo',
        apiVersion: 'v2beta1',
        metadata: {
          name: 'test-dashboard',
          namespace: 'default',
          creationTimestamp: new Date().toISOString(),
          labels: {},
          annotations: {},
          generation: 1,
          resourceVersion: '1',
        },
        spec: {
          title: 'Dashboard with annotation options',
          editable: true,
          preload: false,
          liveNow: false,
          cursorSync: 'Off',
          links: [],
          tags: [],
          timeSettings: {
            from: 'now-6h',
            to: 'now',
            timezone: 'browser',
            hideTimepicker: false,
            autoRefresh: '5s',
            autoRefreshIntervals: ['5s', '10s', '30s'],
            fiscalYearStartMonth: 0,
            weekStart: 'monday',
          },
          variables: [],
          elements: {},
          layout: {
            kind: 'GridLayout',
            spec: { items: [] },
          },
          annotations: [
            {
              kind: 'AnnotationQuery',
              spec: {
                name: 'Annotation with legacy options',
                builtIn: false,
                enable: true,
                hide: false,
                iconColor: 'purple',
                legacyOptions: {
                  expr: 'rate(http_requests_total[5m])',
                  queryType: 'range',
                  legendFormat: '{{method}} {{endpoint}}',
                  useValueAsTime: true,
                  step: '1m',
                },
                query: {
                  kind: 'DataQuery',
                  version: defaultDataQueryKind().version,
                  group: 'prometheus',
                  datasource: {
                    name: 'abc123',
                  },
                  spec: {},
                },
              },
            },
          ],
        },
        access: {
          canSave: true,
          canEdit: true,
          canDelete: true,
          canAdmin: true,
          canStar: true,
          canShare: true,
          annotationsPermissions: {
            dashboard: {
              canAdd: true,
              canEdit: true,
              canDelete: true,
            },
          },
        },
      };

      const scene = transformSaveModelSchemaV2ToScene(dashboardWithAnnotationOptions);

      // Get the annotation layers
      const dataLayerSet = scene.state.$data as DashboardDataLayerSet;
      expect(dataLayerSet).toBeDefined();
      expect(dataLayerSet.state.annotationLayers.length).toBe(2);
      const defaultAnnotationLayer = dataLayerSet.state.annotationLayers[0] as DashboardAnnotationsDataLayer;

      // Verify that the default annotation layer has been correctly initialized
      expect(defaultAnnotationLayer.state.query).toEqual({
        datasource: {
          uid: '-- Grafana --',
          type: 'grafana',
        },
        builtIn: 1,
        enable: true,
        iconColor: 'rgba(0, 211, 255, 1)',
        name: 'Annotations & Alerts',
        hide: true,
        type: 'dashboard',
      });

      const annotationLayer = dataLayerSet.state.annotationLayers[1] as DashboardAnnotationsDataLayer;

      // Verify that the legacyOptions have been merged into the query object
      expect(annotationLayer.state.query).toMatchObject({
        datasource: {
          uid: 'abc123',
          type: 'prometheus',
        },
        name: 'Annotation with legacy options',
        enable: true,
        hide: false,
        iconColor: 'purple',
        expr: 'rate(http_requests_total[5m])',
        queryType: 'range',
        legendFormat: '{{method}} {{endpoint}}',
        useValueAsTime: true,
        step: '1m',
      });
    });

    it('sets hideControlsInKiosk on dashboard controls when enabled in v2 spec', () => {
      const dash = { ...defaultDashboard, spec: { ...defaultDashboard.spec, hideControlsInKiosk: true } };
      expect(transformSaveModelSchemaV2ToScene(dash).state.controls?.state.hideControlsInKiosk).toBe(true);
    });

    it.each([undefined, null, false, 'true', 1, 0, {}, []])(
      'treats non-true hideControlsInKiosk value %p in v2 spec as undefined without throwing',
      (value) => {
        const dash = {
          ...defaultDashboard,
          spec: { ...defaultDashboard.spec, hideControlsInKiosk: value as unknown as boolean },
        };
        expect(transformSaveModelSchemaV2ToScene(dash).state.controls?.state.hideControlsInKiosk).toBeUndefined();
      }
    );
  });
});

describe('elements that share a spec.id', () => {
  function withSharedIds(): DashboardWithAccessInfo<DashboardV2Spec> {
    const dashboard = cloneDeep(defaultDashboard);
    const copy = cloneDeep(getPanelElement(dashboard.spec, 'panel-1')!);
    copy.spec.title = 'Copy';
    dashboard.spec.elements['panel-copy'] = copy;
    const layout = dashboard.spec.layout;
    if (layout.kind !== 'GridLayout') {
      throw new Error('expected a grid layout');
    }
    delete layout.spec.items[0].spec.repeat;
    layout.spec.items.push({
      kind: 'GridLayoutItem',
      spec: { element: { kind: 'ElementReference', name: 'panel-copy' }, height: 10, width: 10, x: 10, y: 0 },
    });
    return dashboard;
  }

  it('keeps both panels when the dashboard is saved', () => {
    const scene = transformSaveModelSchemaV2ToScene(withSharedIds());

    const keys = scene.state.body.getVizPanels().map((panel) => panel.state.key);
    expect(new Set(keys).size).toBe(keys.length);

    const saved = transformSceneToSaveModelSchemaV2(scene);
    expect(Object.keys(saved.elements).sort()).toEqual(['panel-1', 'panel-2', 'panel-copy']);
    expect(saved.elements['panel-1'].spec.title).toBe(defaultDashboard.spec.elements['panel-1'].spec.title);
    expect(saved.elements['panel-copy'].spec.title).toBe('Copy');
    expect(saved.elements['panel-copy'].spec.id).toBe(3);
  });

  it('keeps both panels when the scene is given the stored spec again, as a reload does', () => {
    const dashboard = withSharedIds();
    const scene = transformSaveModelSchemaV2ToScene(cloneDeep(dashboard));

    scene.setInitialSaveModel(dashboard.spec, dashboard.metadata);

    const saved = transformSceneToSaveModelSchemaV2(scene);
    expect(Object.keys(saved.elements).sort()).toEqual(['panel-1', 'panel-2', 'panel-copy']);
    expect(saved.elements['panel-copy'].spec.title).toBe('Copy');
    const baseline = scene.serializer.initialSaveModel;
    expect(baseline && 'elements' in baseline && baseline.elements['panel-copy'].spec.id).toBe(3);
  });

  it('gives a library panel a new id when it shares one with a panel', () => {
    const dashboard = cloneDeep(defaultDashboard);
    getLibraryPanelElement(dashboard.spec, 'panel-2')!.spec.id = 1;

    const spec = withUniqueElementIds(dashboard.spec);

    expect(spec.elements['panel-1'].spec.id).toBe(1);
    expect(spec.elements['panel-2'].spec.id).toBe(2);
  });

  it('picks the next id from the numeric ids when an element has no id', () => {
    const dashboard = cloneDeep(defaultDashboard);
    getLibraryPanelElement(dashboard.spec, 'panel-2')!.spec.id = 1;
    const copy = cloneDeep(getPanelElement(dashboard.spec, 'panel-1')!);
    // @ts-expect-error a spec from the API may omit the id
    delete copy.spec.id;
    dashboard.spec.elements['panel-no-id'] = copy;

    const spec = withUniqueElementIds(dashboard.spec);

    expect(spec.elements['panel-2'].spec.id).toBe(2);
  });

  it('gives a new id to an element whose id save would parse to a taken id', () => {
    const dashboard = cloneDeep(defaultDashboard);
    const copy = cloneDeep(getPanelElement(dashboard.spec, 'panel-1')!);
    // @ts-expect-error a spec from the API may hold the id as a string, which save parses back to 2
    copy.spec.id = '02';
    dashboard.spec.elements['panel-string-id'] = copy;

    const spec = withUniqueElementIds(dashboard.spec);

    expect(spec.elements['panel-2'].spec.id).toBe(2);
    expect(spec.elements['panel-string-id'].spec.id).toBe(3);
  });

  it('keeps the id that save would write for an id that is not a number', () => {
    const dashboard = cloneDeep(defaultDashboard);
    // @ts-expect-error a spec from the API may hold the id as a string
    getPanelElement(dashboard.spec, 'panel-1')!.spec.id = '2';

    const spec = withUniqueElementIds(dashboard.spec);

    expect(spec.elements['panel-1'].spec.id).toBe(2);
    expect(spec.elements['panel-2'].spec.id).toBe(3);
  });

  it('does not give a library panel an id whose element name another element has', () => {
    const dashboard = cloneDeep(defaultDashboard);
    const libraryCopy = cloneDeep(getLibraryPanelElement(dashboard.spec, 'panel-2')!);
    libraryCopy.spec.id = 1;
    dashboard.spec.elements['library-copy'] = libraryCopy;
    const panelCopy = cloneDeep(getPanelElement(dashboard.spec, 'panel-1')!);
    panelCopy.spec.id = 9;
    dashboard.spec.elements['panel-10'] = panelCopy;

    const spec = withUniqueElementIds(dashboard.spec);

    expect(spec.elements['library-copy'].spec.id).toBe(11);
  });

  it('gives a library panel a new id when its saved name belongs to another element', () => {
    const dashboard = cloneDeep(defaultDashboard);
    const libraryCopy = cloneDeep(getLibraryPanelElement(dashboard.spec, 'panel-2')!);
    libraryCopy.spec.id = 7;
    dashboard.spec.elements['library-copy'] = libraryCopy;
    const panelCopy = cloneDeep(getPanelElement(dashboard.spec, 'panel-1')!);
    panelCopy.spec.id = 9;
    dashboard.spec.elements['panel-7'] = panelCopy;

    const spec = withUniqueElementIds(dashboard.spec);

    expect(spec.elements['library-copy'].spec.id).toBe(10);
    expect(spec.elements['panel-7'].spec.id).toBe(9);
  });

  it('returns the same spec when every id is unique', () => {
    expect(withUniqueElementIds(defaultDashboard.spec)).toBe(defaultDashboard.spec);
  });
});
