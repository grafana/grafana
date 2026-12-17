import {
  MappingType,
  type PanelPlugin,
  standardEditorsRegistry,
  standardFieldConfigEditorRegistry,
} from '@grafana/data';
import { getPanelPlugin } from '@grafana/data/test';
import { locationService, reportInteraction, setPluginImportUtils } from '@grafana/runtime';
import { type VizPanel } from '@grafana/scenes';
import {
  type FieldConfigSource,
  type Spec as DashboardV2Spec,
  defaultPanelSpec,
  defaultVizConfigKind,
  type GridLayoutItemKind,
} from '@grafana/schema/apis/dashboard.grafana.app/v2';
import { setTestFlags, testWithFlags } from '@grafana/test-utils/unstable';
import { getAllOptionEditors, getAllStandardFieldConfigs } from 'app/core/components/OptionsUI/registry';

import { CustomDashboardTemplateInteractions } from '../analytics/dashboard-templates/main';
import { type SceneQuestion } from '../questions/types';
import { DashboardScene } from '../scene/DashboardScene';
import { DefaultGridLayoutManager } from '../scene/layout-default/DefaultGridLayoutManager';
import { RowItem } from '../scene/layout-rows/RowItem';
import { RowsLayoutManager } from '../scene/layout-rows/RowsLayoutManager';
import { TabItem } from '../scene/layout-tabs/TabItem';
import { TabsLayoutManager } from '../scene/layout-tabs/TabsLayoutManager';
import nestedDashboard from '../serialization/testfiles/nested_dashboard.json';

import { getCloneKey } from './clone';
import { DashboardInteractions } from './interactions';
import { getTestDashboardSceneFromSaveModel } from './test-utils';
import { trackDashboardSceneCopied, trackDashboardSceneCreatedOrSaved, trackDashboardSceneLoaded } from './tracking';

jest.mock('@grafana/runtime', () => ({
  ...jest.requireActual('@grafana/runtime'),
  reportInteraction: jest.fn(),
  getDataSourceSrv: () => ({
    getInstanceSettings: () => {
      return { apiVersion: 'v1', meta: { multiValueFilterOperators: true } };
    },
  }),
}));

// mock useSaveDashboardMutation
jest.mock('app/features/browse-dashboards/api/browseDashboardsAPI', () => ({
  useSaveDashboardMutation: () => [() => Promise.resolve({ data: { version: 2, uid: 'new-uid' } })],
}));

jest.mock('../analytics/dashboard-templates/main', () => ({
  CustomDashboardTemplateInteractions: {
    dashboardSavedFromTemplate: jest.fn(),
  },
}));

// Unset, panels never load a plugin; a test sets it to load one synchronously on activation
let cachedPanelPlugin: PanelPlugin | undefined;

setPluginImportUtils({
  importPanelPlugin: (id: string) => Promise.resolve(cachedPanelPlugin ?? getPanelPlugin({})),
  getPanelPluginFromCache: (id: string) => cachedPanelPlugin,
});

// The real option editors, so a panel with a loaded plugin tells number inputs from sliders
standardEditorsRegistry.setInit(getAllOptionEditors);
standardFieldConfigEditorRegistry.setInit(getAllStandardFieldConfigs);

export function buildTestScene() {
  const dashboard = getTestDashboardSceneFromSaveModel(nestedDashboard as Partial<DashboardV2Spec>);
  return dashboard;
}

function buildSceneWithTextPanels(
  panelOptions: Array<Record<string, unknown>>,
  fieldConfigs: FieldConfigSource[] = []
) {
  const elements: DashboardV2Spec['elements'] = {};
  const items: GridLayoutItemKind[] = [];

  panelOptions.forEach((options, index) => {
    const name = `text-panel-${index}`;

    elements[name] = {
      kind: 'Panel',
      spec: {
        ...defaultPanelSpec(),
        id: index + 1,
        title: name,
        vizConfig: {
          ...defaultVizConfigKind(),
          group: 'text',
          spec: { options, fieldConfig: fieldConfigs[index] ?? { defaults: {}, overrides: [] } },
        },
      },
    };

    items.push({
      kind: 'GridLayoutItem',
      spec: { x: 0, y: index * 8, width: 12, height: 8, element: { kind: 'ElementReference', name } },
    });
  });

  return getTestDashboardSceneFromSaveModel({
    elements,
    layout: { kind: 'GridLayout', spec: { items } },
  });
}

function buildSceneWithTablePanels(count: number) {
  const elements: DashboardV2Spec['elements'] = {};
  const items: GridLayoutItemKind[] = [];

  for (let index = 0; index < count; index++) {
    const name = `table-panel-${index}`;

    elements[name] = {
      kind: 'Panel',
      spec: {
        ...defaultPanelSpec(),
        id: index + 1,
        title: name,
        vizConfig: {
          ...defaultVizConfigKind(),
          group: 'table',
          spec: { options: {}, fieldConfig: { defaults: {}, overrides: [] } },
        },
      },
    };

    items.push({
      kind: 'GridLayoutItem',
      spec: { x: 0, y: index * 8, width: 12, height: 8, element: { kind: 'ElementReference', name } },
    });
  }

  return getTestDashboardSceneFromSaveModel({
    elements,
    layout: { kind: 'GridLayout', spec: { items } },
  });
}

const defaultFlags = { dashboardNewLayouts: true };

describe('dashboard tracking', () => {
  beforeEach(() => {
    setTestFlags(defaultFlags);
  });
  afterEach(() => {
    setTestFlags({});
    jest.clearAllMocks();
    jest.resetAllMocks();
  });

  describe('save v2 dashboard tracking', () => {
    it('should call report interaction with correct parameters when saving a new dashboard', async () => {
      const scene = buildTestScene();
      await trackDashboardSceneCreatedOrSaved(true, scene, { name: 'new dashboard', url: 'new-url', diff_count: 5 });
      expect(reportInteraction).toHaveBeenCalledWith('grafana_dashboard_created', {
        isDynamicDashboard: true,
        uid: 'dashboard-test',
        name: 'new dashboard',
        url: 'new-url',
        numPanels: 6,
        numRows: 6,
        numTabs: 4,
        conditionalRenderRules: 3,
        autoLayoutCount: 3,
        customGridLayoutCount: 2,
        panelsByDatasourceType: {
          cloudwatch: 5,
          datasource: 1,
        },
        variable_type_custom_count: 3,
        variable_type_custom_csv_count: 2,
        variable_type_custom_json_count: 1,
        variable_type_query_count: 1,
        variable_type_datasource_count: 1,
        variable_type_adhoc_count: 1,
        diff_count: 5,
      });
    });

    it('should include transformation and expression counts when provided', async () => {
      const scene = buildTestScene();
      await trackDashboardSceneCreatedOrSaved(true, scene, {
        name: 'new dashboard',
        url: 'new-url',
        diff_count: 7,
        transformation_counts: { organize: 2, reduce: 1 },
        expression_counts: { sql: 3, math: 1 },
      });
      expect(reportInteraction).toHaveBeenCalledWith('grafana_dashboard_created', {
        isDynamicDashboard: true,
        uid: 'dashboard-test',
        name: 'new dashboard',
        url: 'new-url',
        numPanels: 6,
        numRows: 6,
        numTabs: 4,
        conditionalRenderRules: 3,
        autoLayoutCount: 3,
        customGridLayoutCount: 2,
        panelsByDatasourceType: {
          cloudwatch: 5,
          datasource: 1,
        },
        variable_type_custom_count: 3,
        variable_type_custom_csv_count: 2,
        variable_type_custom_json_count: 1,
        variable_type_query_count: 1,
        variable_type_datasource_count: 1,
        variable_type_adhoc_count: 1,
        transformation_counts: { organize: 2, reduce: 1 },
        expression_counts: { sql: 3, math: 1 },
        diff_count: 7,
      });
    });
  });

  describe('dashboardSavedFromTemplate', () => {
    afterEach(() => {
      setTestFlags({});
      locationService.push('/');
    });

    it('fires when on the template route with dashboardTemplateUid and the FF is enabled', async () => {
      setTestFlags({ 'grafana.customDashboardTemplates': true, ...defaultFlags });
      locationService.push('/dashboard/template?dashboardTemplateUid=tpl-42');
      const scene = buildTestScene();
      await trackDashboardSceneCreatedOrSaved(true, scene, { name: 'n', url: 'u', diff_count: 0 });

      expect(CustomDashboardTemplateInteractions.dashboardSavedFromTemplate).toHaveBeenCalledWith({
        dashboardUid: 'dashboard-test',
        templateUid: 'tpl-42',
      });
    });

    it('does not fire when the route is something other than /dashboard/template', async () => {
      setTestFlags({ 'grafana.customDashboardTemplates': true, ...defaultFlags });
      locationService.push('/d/abc/my-dash?dashboardTemplateUid=tpl-42');
      const scene = buildTestScene();
      await trackDashboardSceneCreatedOrSaved(true, scene, { name: 'n', url: 'u', diff_count: 0 });

      expect(CustomDashboardTemplateInteractions.dashboardSavedFromTemplate).not.toHaveBeenCalled();
    });

    it('fires for the draft the Assistant made of the template, saved from its page with the template params', async () => {
      setTestFlags({ 'grafana.customDashboardTemplates': true, ...defaultFlags });
      locationService.push('/d/new-uid?pendingChanges=chat-1&dashboardTemplateUid=tpl-42');
      const scene = buildTestScene();
      await trackDashboardSceneCreatedOrSaved(true, scene, { name: 'n', url: 'u', diff_count: 0 });

      expect(CustomDashboardTemplateInteractions.dashboardSavedFromTemplate).toHaveBeenCalledWith({
        dashboardUid: 'dashboard-test',
        templateUid: 'tpl-42',
      });
    });

    it('reads the page the save happened on, though the save moves the page right after', async () => {
      setTestFlags({ 'grafana.customDashboardTemplates': true, ...defaultFlags });
      locationService.push('/dashboard/template?dashboardTemplateUid=tpl-42');
      const scene = buildTestScene();
      const tracked = trackDashboardSceneCreatedOrSaved(true, scene, { name: 'n', url: 'u', diff_count: 0 });
      locationService.push('/d/dashboard-test/saved');
      await tracked;

      expect(CustomDashboardTemplateInteractions.dashboardSavedFromTemplate).toHaveBeenCalledWith({
        dashboardUid: 'dashboard-test',
        templateUid: 'tpl-42',
      });
    });

    it('does not fire when dashboardTemplateUid is missing from the URL', async () => {
      setTestFlags({ 'grafana.customDashboardTemplates': true });
      locationService.push('/dashboard/template');
      const scene = buildTestScene();
      await trackDashboardSceneCreatedOrSaved(true, scene, { name: 'n', url: 'u', diff_count: 0 });

      expect(CustomDashboardTemplateInteractions.dashboardSavedFromTemplate).not.toHaveBeenCalled();
    });

    it('does not fire when the feature flag is disabled', async () => {
      setTestFlags({ 'grafana.customDashboardTemplates': false });
      locationService.push('/dashboard/template?dashboardTemplateUid=tpl-42');
      const scene = buildTestScene();
      await trackDashboardSceneCreatedOrSaved(true, scene, { name: 'n', url: 'u', diff_count: 0 });

      expect(CustomDashboardTemplateInteractions.dashboardSavedFromTemplate).not.toHaveBeenCalled();
    });
  });

  describe('init v2 dashboard tracking', () => {
    it('should call report interaction with correct parameters when a dashboard has been initialized', async () => {
      const scene = buildTestScene();
      trackDashboardSceneLoaded(scene, 42);
      expect(reportInteraction).toHaveBeenCalledWith('dashboards_init_dashboard_completed', {
        isDynamicDashboard: true,
        duration: 42,
        isScene: true,
        tabCount: 4,
        rowCount: 2,
        templateVariableCount: 6,
        maxNestingLevel: 3,
        panel_type_timeseries_count: 6,
        panels_count: 6,
        schemaVersion: 42,
        settings_livenow: true,
        settings_nowdelay: undefined,
        dashStructure:
          '[{"kind":"row","children":[{"kind":"row","children":[{"kind":"tab","children":[{"kind":"panel"},{"kind":"panel"},{"kind":"panel"}]},{"kind":"tab","children":[]}]},{"kind":"row","children":[{"kind":"row","children":[{"kind":"panel"}]}]}]},{"kind":"row","children":[{"kind":"row","children":[{"kind":"tab","children":[{"kind":"panel"}]},{"kind":"tab","children":[{"kind":"panel"}]}]}]}]',
        conditionalRenderRules: 3,
        autoLayoutCount: 3,
        customGridLayoutCount: 2,
        theme: undefined,
        title: 'Cloudwatch ec2 new layout',
        uid: 'dashboard-test',
        variable_type_custom_count: 3,
        variable_type_custom_csv_count: 2,
        variable_type_custom_json_count: 1,
        variable_type_query_count: 1,
        variable_type_datasource_count: 1,
        variable_type_adhoc_count: 1,
        varsWithDataSource: [
          {
            datasource: 'cloudwatch',
            type: 'query',
          },
          {
            datasource: 'opensearch',
            type: 'adhoc',
          },
          {
            datasource: 'bigquery',
            type: 'datasource',
          },
        ],
        hasEditPermissions: true,
        hasSavePermissions: true,
      });
    });
  });

  describe('global variables interactions', () => {
    it('reports dashboards_predefined_variables_loaded', () => {
      DashboardInteractions.predefinedVariablesLoaded({
        global_count: 2,
        folder_count: 1,
        total_count: 3,
        mode: 'all',
      });

      expect(reportInteraction).toHaveBeenCalledWith('dashboards_predefined_variables_loaded', {
        global_count: 2,
        folder_count: 1,
        total_count: 3,
        mode: 'all',
        isDynamicDashboard: true,
      });
    });

    it('reports dashboards_predefined_variable_toggled without a variable name', () => {
      DashboardInteractions.predefinedVariableToggled({
        scope: 'global',
        checked: true,
      });

      expect(reportInteraction).toHaveBeenCalledWith('dashboards_predefined_variable_toggled', {
        scope: 'global',
        checked: true,
        isDynamicDashboard: true,
      });
    });
  });

  describe('panel option variable usage tracking', () => {
    testWithFlags({ 'grafana.panelOptionInterpolation': true, ...defaultFlags });

    it('counts the panels that set options from variables on load', () => {
      const scene = buildSceneWithTextPanels(
        [{}, {}, {}, {}],
        [
          { defaults: { varMappings: { min: '$min' } }, overrides: [] },
          {
            defaults: {},
            overrides: [
              {
                matcher: { id: 'byName', options: 'A' },
                properties: [
                  {
                    id: 'thresholds',
                    value: { mode: 'absolute', steps: [{ value: 0, color: 'red', valueExpr: '$t' }] },
                  },
                ],
              },
            ],
          },
          {
            defaults: {
              varMappings: { unit: '$unit' },
              mappings: [{ type: MappingType.ValueToText, options: { 1: { text: 'Host ${host}' } } }],
            },
            overrides: [],
          },
          {
            defaults: { mappings: [{ type: MappingType.ValueToText, options: { 1: { text: 'Costs in $' } } }] },
            overrides: [],
          },
        ]
      );
      const counts = { panel_count: 3, field_config_count: 2, threshold_count: 1, value_mapping_count: 1 };

      trackDashboardSceneLoaded(scene, 42);

      expect(reportInteraction).toHaveBeenCalledWith('dashboards_panel_option_variable_usage', {
        ...counts,
        trigger: 'load',
        dashboard_uid: 'dashboard-test',
        isDynamicDashboard: true,
      });
    });

    it('adds the options used, with how many panels use each, to the save event', async () => {
      const thresholds = { mode: 'absolute', steps: [{ value: 0, color: 'red', valueExpr: '$t' }] };
      const scene = buildSceneWithTextPanels(
        [{}, {}, {}, {}, {}],
        [
          {
            defaults: { varMappings: { min: '$min', 'custom.fillOpacity': '$o' } },
            overrides: [
              { matcher: { id: 'byName', options: 'A' }, properties: [{ id: 'varMappings.min', value: '$m' }] },
            ],
          },
          { defaults: { varMappings: { min: '$min' } }, overrides: [] },
          {
            defaults: {},
            overrides: [
              { matcher: { id: 'byName', options: 'A' }, properties: [{ id: 'thresholds', value: thresholds }] },
            ],
          },
          {
            defaults: { mappings: [{ type: MappingType.ValueToText, options: { 1: { text: 'Host ${host}' } } }] },
            overrides: [],
          },
          { defaults: { min: 0 }, overrides: [] },
        ]
      );

      await trackDashboardSceneCreatedOrSaved(false, scene, { name: 'name', url: 'url', diff_count: 0 });

      expect(reportInteraction).toHaveBeenCalledWith('dashboards_panel_option_variable_usage', {
        panel_count: 4,
        field_config_count: 2,
        threshold_count: 1,
        value_mapping_count: 1,
        options: 'custom.fillOpacity:1,mappings:1,min:2,thresholds:1',
        trigger: 'save',
        dashboard_uid: 'dashboard-test',
        isDynamicDashboard: true,
      });
    });

    describe('on save', () => {
      type TestScene = ReturnType<typeof buildSceneWithTextPanels>;

      const minMapped: FieldConfigSource = { defaults: { varMappings: { min: '$min' } }, overrides: [] };
      const save = (scene: TestScene, isNew = false) =>
        trackDashboardSceneCreatedOrSaved(isNew, scene, { name: 'name', url: 'url', diff_count: 0 });
      const setDefaults = (scene: TestScene, defaults: VizPanel['state']['fieldConfig']['defaults']) =>
        scene.state.body.getVizPanels()[0].setState({ fieldConfig: { defaults, overrides: [] } });
      const savedUsage = () =>
        jest
          .mocked(reportInteraction)
          .mock.calls.filter(
            ([name, properties]) => name === 'dashboards_panel_option_variable_usage' && properties?.trigger === 'save'
          )
          .map(([, properties]) => properties);

      it('sends nothing on save when the usage is the same as on load', async () => {
        const scene = buildSceneWithTextPanels([{}], [minMapped]);
        trackDashboardSceneLoaded(scene, 42);

        await save(scene);

        expect(reportInteraction).toHaveBeenCalledWith('grafana_dashboard_saved', expect.anything());
        expect(savedUsage()).toEqual([]);
      });

      it('reports a change once, and nothing for a following save without changes', async () => {
        const scene = buildSceneWithTextPanels([{}], [minMapped]);
        trackDashboardSceneLoaded(scene, 42);
        setDefaults(scene, { varMappings: { min: '$min', max: '$max' } });

        await save(scene);
        await save(scene);

        expect(savedUsage()).toEqual([
          {
            panel_count: 1,
            field_config_count: 1,
            threshold_count: 0,
            value_mapping_count: 0,
            options: 'max:1,min:1',
            trigger: 'save',
            dashboard_uid: 'dashboard-test',
            isDynamicDashboard: true,
          },
        ]);
      });

      it('reports an empty usage when the last expression is removed', async () => {
        const scene = buildSceneWithTextPanels([{}], [minMapped]);
        trackDashboardSceneLoaded(scene, 42);
        setDefaults(scene, {});

        await save(scene);

        expect(savedUsage()).toEqual([
          {
            panel_count: 0,
            field_config_count: 0,
            threshold_count: 0,
            value_mapping_count: 0,
            options: '',
            trigger: 'save',
            dashboard_uid: 'dashboard-test',
            isDynamicDashboard: true,
          },
        ]);
      });

      it('sends nothing for a new dashboard saved without expressions', async () => {
        const scene = buildSceneWithTextPanels([{}], [{ defaults: { min: 0 }, overrides: [] }]);

        await save(scene, true);

        expect(reportInteraction).toHaveBeenCalledWith('grafana_dashboard_created', expect.anything());
        expect(savedUsage()).toEqual([]);
      });

      it('reports a copy saved with Save as, though its usage matches the original', () => {
        const scene = buildSceneWithTextPanels([{}], [minMapped]);
        trackDashboardSceneLoaded(scene, 42);
        // Saving a copy gives the scene the copy's uid before the save is tracked
        scene.setState({ uid: 'copy-uid' });

        trackDashboardSceneCopied(scene, { name: 'name', url: 'url', diff_count: 0 });

        expect(reportInteraction).toHaveBeenCalledWith('grafana_dashboard_copied', expect.anything());
        expect(savedUsage()).toEqual([expect.objectContaining({ options: 'min:1', dashboard_uid: 'copy-uid' })]);
      });
    });

    it('does not count an expression the panel ignores once its plugin has loaded', () => {
      const plugin = getPanelPlugin({ id: 'text' }).useFieldConfig({
        useCustomConfig: (builder) =>
          builder.addSliderInput({ path: 'lineWidth', name: 'Line width', settings: { min: 0, max: 10, step: 1 } }),
      });
      cachedPanelPlugin = plugin;
      const scene = buildSceneWithTextPanels(
        [{}, {}],
        [
          { defaults: { varMappings: { 'custom.lineWidth': '$w' } }, overrides: [] },
          { defaults: { varMappings: { min: '$min' } }, overrides: [] },
        ]
      );
      const panels = scene.state.body.getVizPanels();
      // Only the plugin load matters here, so the panels don't run queries
      panels.forEach((panel) => panel.setState({ $data: undefined }));
      const deactivate = panels.map((panel) => panel.activate());

      try {
        expect(panels.map((panel) => panel.getPlugin())).toEqual([plugin, plugin]);

        trackDashboardSceneLoaded(scene, 42);

        expect(reportInteraction).toHaveBeenCalledWith(
          'dashboards_panel_option_variable_usage',
          expect.objectContaining({ panel_count: 1, field_config_count: 1, trigger: 'load' })
        );
      } finally {
        deactivate.forEach((fn) => fn());
        cachedPanelPlugin = undefined;
      }
    });

    it.each([
      ['overrides', { defaults: { varMappings: { min: '$min' } }, overrides: null }],
      [
        'override properties',
        {
          defaults: { varMappings: { min: '$min' } },
          overrides: [{ matcher: { id: 'byName', options: 'A' }, properties: null }],
        },
      ],
      [
        'defaults',
        {
          defaults: null,
          overrides: [
            {
              matcher: { id: 'byName', options: 'A' },
              properties: [
                {
                  id: 'thresholds',
                  value: { mode: 'absolute', steps: [{ value: 0, color: 'red', valueExpr: '$t' }] },
                },
              ],
            },
          ],
        },
      ],
    ])('does not throw for panels whose saved field config has null %s', (_, fieldConfig) => {
      const scene = buildSceneWithTextPanels([{}], [{ defaults: {}, overrides: [] }]);
      scene.state.body.getVizPanels()[0].setState({ fieldConfig } as unknown as Partial<VizPanel['state']>);

      expect(() => trackDashboardSceneLoaded(scene, 42)).not.toThrow();
      expect(reportInteraction).toHaveBeenCalledWith(
        'dashboards_panel_option_variable_usage',
        expect.objectContaining({ panel_count: 1, trigger: 'load' })
      );
    });

    it.each([
      ['the flag is off', { defaults: { varMappings: { min: '$min' } }, overrides: [] }, false, true],
      ['the dashboard is not v2', { defaults: { varMappings: { min: '$min' } }, overrides: [] }, true, false],
      ['no panel uses variables', { defaults: { min: 0 }, overrides: [] }, true, true],
    ])('does not report on load or save when %s', async (_, fieldConfig, isFlagOn, isV2) => {
      setTestFlags({ 'grafana.panelOptionInterpolation': isFlagOn, ...defaultFlags });
      const scene = buildSceneWithTextPanels([{}], [fieldConfig]);
      jest.spyOn(scene, 'isV2').mockReturnValue(isV2);

      trackDashboardSceneLoaded(scene, 42);
      await trackDashboardSceneCreatedOrSaved(false, scene, { name: 'name', url: 'url', diff_count: 0 });

      expect(reportInteraction).toHaveBeenCalledWith('grafana_dashboard_saved', expect.anything());
      expect(reportInteraction).not.toHaveBeenCalledWith('dashboards_panel_option_variable_usage', expect.anything());
    });
  });

  describe('text panel usage tracking', () => {
    const mermaidMarkdown = '# Diagram\n\n```mermaid\ngraph TD;\nA-->B;\n```';

    testWithFlags({ 'grafana.newTextPanel': true, ...defaultFlags });

    it('counts the features used by every text panel on the dashboard', () => {
      const scene = buildSceneWithTextPanels([
        { mode: 'markdown', content: mermaidMarkdown },
        { mode: 'html', content: '<pre class="mermaid">graph TD;A-->B;</pre>' },
        { mode: 'markdown', content: 'Hello {{ data.0.value }}', renderMode: 'perRow' },
        { mode: 'markdown', content: 'Last value is ${__value.text}' },
        { mode: 'markdown', content: '~~~mermaid\ngraph TD;\nA-->B;\n~~~' },
        { content: mermaidMarkdown },
      ]);

      trackDashboardSceneLoaded(scene, 42);

      expect(reportInteraction).toHaveBeenCalledWith('dashboards_text_panel_usage', {
        isDynamicDashboard: true,
        dashboard_uid: 'dashboard-test',
        mermaid_count: 4,
        handlebars_count: 1,
        data_macro_count: 1,
        per_row_count: 1,
      });
    });

    it('does not count diagrams or templates in code mode, where neither one renders', () => {
      const scene = buildSceneWithTextPanels([{ mode: 'code', content: `${mermaidMarkdown}\n{{ data.0.value }}` }]);

      trackDashboardSceneLoaded(scene, 42);

      expect(reportInteraction).toHaveBeenCalledWith(
        'dashboards_text_panel_usage',
        expect.objectContaining({ mermaid_count: 0, handlebars_count: 0 })
      );
    });

    it('does not report for a dashboard without a text panel', () => {
      trackDashboardSceneLoaded(buildTestScene(), 42);

      expect(reportInteraction).not.toHaveBeenCalledWith('dashboards_text_panel_usage', expect.anything());
    });

    it.each([
      ['the v2 panel is off', { 'grafana.newTextPanel': false }],
      ['the flag is unset', {}],
    ])('does not report when %s, since none of the features would render', (_, flags) => {
      setTestFlags(flags);

      trackDashboardSceneLoaded(buildSceneWithTextPanels([{ mode: 'markdown', content: mermaidMarkdown }]), 42);

      expect(reportInteraction).not.toHaveBeenCalledWith('dashboards_text_panel_usage', expect.anything());
    });
  });

  describe('table panel usage tracking', () => {
    it('counts every table panel when table.refresh is enabled', () => {
      setTestFlags({ 'table.refresh': true, ...defaultFlags });

      trackDashboardSceneLoaded(buildSceneWithTablePanels(2), 42);

      expect(reportInteraction).toHaveBeenCalledWith('dashboards_table_panel_usage', {
        isDynamicDashboard: true,
        dashboard_uid: 'dashboard-test',
        table_panel_count: 2,
      });
    });

    it('does not report for a dashboard without a table panel', () => {
      setTestFlags({ 'table.refresh': true, ...defaultFlags });

      trackDashboardSceneLoaded(buildTestScene(), 42);

      expect(reportInteraction).not.toHaveBeenCalledWith('dashboards_table_panel_usage', expect.anything());
    });

    it('does not report when table.refresh is disabled', () => {
      setTestFlags({ 'table.refresh': false, ...defaultFlags });

      trackDashboardSceneLoaded(buildSceneWithTablePanels(2), 42);

      expect(reportInteraction).not.toHaveBeenCalledWith('dashboards_table_panel_usage', expect.anything());
    });
  });

  describe('questions usage tracking', () => {
    const questionsFlags = { 'grafana.dashboardQuestions': true, ...defaultFlags };

    it('counts the questions on the dashboard, its rows, and its tabs on load, leaving out repeated rows', () => {
      setTestFlags(questionsFlags);

      trackDashboardSceneLoaded(
        buildSceneWithQuestions({
          dashboard: [{ text: 'What stands out?', title: 'Overview' }],
          row: [{ text: 'Why did errors rise?', sources: [{ panelId: 1 }] }, { text: 'Which services failed?' }],
          tab: [{ text: 'Is latency up?', title: '  ' }],
        }),
        42
      );

      expect(reportInteraction).toHaveBeenCalledWith('dashboards_questions_usage', {
        isDynamicDashboard: true,
        trigger: 'load',
        dashboard_uid: 'questions-dashboard',
        dashboard_question_count: 1,
        row_question_count: 2,
        tab_question_count: 1,
        with_title_count: 1,
        with_sources_count: 1,
      });
    });

    it('counts the questions when the dashboard is saved', async () => {
      setTestFlags(questionsFlags);

      await trackDashboardSceneCreatedOrSaved(false, buildSceneWithQuestions({ tab: [{ text: 'Is latency up?' }] }), {
        name: 'n',
        url: 'u',
        diff_count: 1,
      });

      expect(reportInteraction).toHaveBeenCalledWith('dashboards_questions_usage', {
        isDynamicDashboard: true,
        trigger: 'save',
        dashboard_uid: 'questions-dashboard',
        dashboard_question_count: 0,
        row_question_count: 0,
        tab_question_count: 1,
        with_title_count: 0,
        with_sources_count: 0,
      });
    });

    // The copy is saved from the same scene, which then holds the copy's uid.
    it('counts the questions when the dashboard is saved as a copy', () => {
      setTestFlags(questionsFlags);

      trackDashboardSceneCopied(buildSceneWithQuestions({ dashboard: [{ text: 'What stands out?' }] }), {
        name: 'n',
        url: 'u',
        diff_count: 0,
      });

      expect(reportInteraction).toHaveBeenCalledWith('dashboards_questions_usage', {
        isDynamicDashboard: true,
        trigger: 'save',
        dashboard_uid: 'questions-dashboard',
        dashboard_question_count: 1,
        row_question_count: 0,
        tab_question_count: 0,
        with_title_count: 0,
        with_sources_count: 0,
      });
    });

    it.each<{
      reason: string;
      flags: Record<string, boolean>;
      questions: Parameters<typeof buildSceneWithQuestions>[0];
      version: 'v1' | 'v2';
    }>([
      { reason: 'the dashboard holds no questions', flags: questionsFlags, questions: {}, version: 'v2' },
      {
        reason: 'grafana.dashboardQuestions is off',
        flags: defaultFlags,
        questions: { dashboard: [{ text: 'What stands out?' }] },
        version: 'v2',
      },
      // A v1 save drops the questions.
      {
        reason: 'the dashboard saves as v1',
        flags: questionsFlags,
        questions: { dashboard: [{ text: 'What stands out?' }] },
        version: 'v1',
      },
    ])('does not report when $reason', ({ flags, questions, version }) => {
      setTestFlags(flags);

      trackDashboardSceneLoaded(buildSceneWithQuestions(questions, version), 42);

      expect(reportInteraction).toHaveBeenCalledWith('dashboards_init_dashboard_completed', expect.anything());
      expect(reportInteraction).not.toHaveBeenCalledWith('dashboards_questions_usage', expect.anything());
    });
  });
});

/** A row with `row` questions, repeated once, and a row holding a tab with `tab` questions. */
function buildSceneWithQuestions(
  questions: { dashboard?: SceneQuestion[]; row?: SceneQuestion[]; tab?: SceneQuestion[] },
  serializerVersion: 'v1' | 'v2' = 'v2'
) {
  const row = new RowItem({ key: 'row-1', layout: DefaultGridLayoutManager.createEmpty(), questions: questions.row });
  const cloneKey = getCloneKey('row-1', 1);
  row.setState({
    repeatedRows: [
      row.clone({ key: cloneKey, repeatSourceKey: 'row-1', layout: row.getLayout().cloneLayout(cloneKey, false) }),
    ],
  });
  const tab = new TabItem({ layout: DefaultGridLayoutManager.createEmpty(), questions: questions.tab });
  const tabsRow = new RowItem({ layout: new TabsLayoutManager({ tabs: [tab] }) });

  return new DashboardScene(
    {
      uid: 'questions-dashboard',
      questions: questions.dashboard,
      body: new RowsLayoutManager({ rows: [row, tabsRow] }),
    },
    serializerVersion
  );
}
