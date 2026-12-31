import { find } from 'lodash';
import { getQueryOptions } from 'test/helpers/getQueryOptions';
import { MockObservableDataSourceApi } from 'test/mocks/datasource_srv';

import {
  type DataSourceInstanceSettings,
  type DataSourceRef,
  type PanelPluginMeta,
  type TypedVariableModel,
  LoadingState,
} from '@grafana/data';
import { getDataSourceInstance, setTemplateSrv } from '@grafana/runtime';
import { setPanelPluginMetas } from '@grafana/runtime/internal';
import { type Dashboard, DashboardCursorSync, ThresholdsMode } from '@grafana/schema';
import {
  type DataQueryKind,
  type Spec as DashboardV2Spec,
  type DatasourceVariableKind,
  type LibraryPanelKind,
  type PanelKind,
  type QueryVariableKind,
  type GroupByVariableKind,
  type AdhocVariableKind,
} from '@grafana/schema/apis/dashboard.grafana.app/v2';
import { handyTestingSchema } from '@grafana/schema/apis/dashboard.grafana.app/v2/examples';
import config from 'app/core/config';
import { buildPanelKind } from 'app/features/dashboard/api/ResponseTransformers';
import { DashboardModel } from 'app/features/dashboard/state/DashboardModel';
import { getLibraryPanel } from 'app/features/library-panels/state/api';
import { TemplateSrv } from 'app/features/templating/template_srv';
import { createAdHocVariableAdapter } from 'app/features/variables/adhoc/adapter';
import { SHARED_DASHBOARD_QUERY } from 'app/plugins/datasource/dashboard/constants';
import { MixedDatasource } from 'app/plugins/datasource/mixed/MixedDataSource';

import { LibraryElementKind } from '../../../library-panels/types';
import { type DashboardJson } from '../../../manage-dashboards/types';
import { variableAdapters } from '../../../variables/adapters';
import { createConstantVariableAdapter } from '../../../variables/constant/adapter';
import { createDataSourceVariableAdapter } from '../../../variables/datasource/adapter';
import { createQueryVariableAdapter } from '../../../variables/query/adapter';
import { getPanelDataSource, panelQueryKindToSceneQuery } from '../../serialization/layoutSerializers/utils';

import {
  makeExportableV1,
  makeExportableV2,
  type LibraryElementExport,
  ExportLabel,
  ExportDatasourceName,
} from './exporters';

jest.mock('@grafana/data', () => ({
  ...jest.requireActual('@grafana/data'),
  store: {
    getBool: jest.fn(),
    getObject: jest.fn((_a, b) => b),
    get: jest.fn(),
  },
}));

jest.mock('@grafana/runtime', () => ({
  ...jest.requireActual('@grafana/runtime'),
  getDataSourceSrv: () => {
    return {
      get: (v: string | DataSourceRef) => {
        const s = getStubInstanceSettings(v);
        return Promise.resolve(s);
      },
      getInstanceSettings: getStubInstanceSettings,
    };
  },
  config: {
    theme2: jest.requireActual('@grafana/data').createTheme(),
    buildInfo: {},
    apps: {},
    featureToggles: {
      newVariables: false,
    },
    unifiedAlerting: {
      minInterval: '10s',
    },
  },
  getDataSourceInstance: jest.fn((v: string | DataSourceRef) => Promise.resolve(getStubInstanceSettings(v))),
  getDataSourceInstanceSettings: (v: string | DataSourceRef) => Promise.resolve(getStubInstanceSettings(v)),
}));
jest.mock('app/features/library-panels/state/api', () => ({
  getLibraryPanel: jest.fn().mockImplementation((uid: string) => {
    if (uid === 'test-library-panel-uid') {
      return Promise.resolve({
        name: 'Test Library Panel',
        uid: 'test-library-panel-uid',
        model: {
          type: 'timeseries',
          datasource: {
            type: 'testdb',
            uid: 'gfdb',
          },
          targets: [
            {
              refId: 'A',
              datasource: {
                type: 'testdb',
                uid: 'gfdb',
              },
            },
          ],
          id: 123,
          title: 'Test Library Panel',
        },
      });
    }
    if (uid === 'invalid-uid') {
      return Promise.reject(new Error('Library panel not found'));
    }
    // Default behavior for other UIDs
    return Promise.resolve({
      name: 'Testing lib panel 1',
      uid: 'abc-123',
      model: {
        type: 'graph',
        datasource: {
          type: 'testdb',
          uid: '${DS_GFDB}',
        },
        targets: [
          {
            refId: 'A',
            datasource: {
              type: 'testdb',
              uid: '${DS_GFDB}',
            },
          },
        ],
      },
    });
  }),
}));

variableAdapters.register(createQueryVariableAdapter());
variableAdapters.register(createConstantVariableAdapter());
variableAdapters.register(createDataSourceVariableAdapter());
variableAdapters.register(createAdHocVariableAdapter());

describe('dashboard exporter v1', () => {
  it('handles a default datasource in a template variable', async () => {
    const dashboard: any = {
      templating: {
        list: [
          {
            current: {},
            definition: 'test',
            error: {},
            hide: 0,
            includeAll: false,
            multi: false,
            name: 'query0',
            options: [],
            query: {
              query: 'test',
              refId: 'StandardVariableQuery',
            },
            refresh: 1,
            regex: '',
            skipUrlSync: false,
            sort: 0,
            type: 'query',
          },
        ],
      },
    };
    const dashboardModel = new DashboardModel(dashboard, undefined, {
      getVariablesFromState: () => dashboard.templating.list,
    });

    const exported: any = await makeExportableV1(dashboardModel);
    expect(exported.templating.list[0].datasource.uid).toBe('${DS_GFDB}');
  });

  it('templateize datasource uid in a datasource variable that is used in a panel', async () => {
    const dashboard: Dashboard = {
      title: 'My dashboard',
      revision: 1,
      editable: false,
      graphTooltip: DashboardCursorSync.Off,
      schemaVersion: 1,
      timepicker: { hidden: true },
      timezone: '',
      panels: [
        {
          id: 1,
          type: 'timeseries',
          title: 'My panel title',
          gridPos: { x: 0, y: 0, w: 1, h: 1 },
          datasource: {
            type: 'prometheus',
            uid: '${ds_var}',
          },
        },
      ],
      templating: {
        list: [
          {
            current: {
              selected: false,
              text: 'my-prometheus-datasource',
              value: 'my-prometheus-datasource-uid',
            },
            hide: 0,
            includeAll: false,
            multi: false,
            name: 'ds_var',
            options: [],
            query: 'prometheus',
            refresh: 1,
            regex: '',
            skipUrlSync: false,
            type: 'datasource',
          },
        ],
      },
    };
    const dashboardModel = new DashboardModel(dashboard, undefined, {
      getVariablesFromState: () => dashboard.templating!.list! as TypedVariableModel[],
    });
    const exported = (await makeExportableV1(dashboardModel)) as DashboardJson;
    const value = exported?.templating?.list ? exported?.templating?.list[0].current : '';
    expect(value).toEqual({
      selected: true,
      text: '',
      value: '${DS_GFDB}',
    });
  });

  it('replaces datasource ref in library panel', async () => {
    const dashboard: Dashboard = {
      editable: true,
      graphTooltip: 1,
      schemaVersion: 38,
      panels: [
        {
          id: 1,
          title: 'Panel title',
          type: 'timeseries',
          options: {
            cellHeight: 'sm',
            footer: {
              countRows: false,
              fields: '',
              reducer: ['sum'],
              show: false,
            },
            showHeader: true,
          },
          transformations: [],
          transparent: false,
          fieldConfig: {
            defaults: {
              custom: {
                align: 'auto',
                cellOptions: {
                  type: 'auto',
                },
                inspect: false,
              },
              mappings: [],
              thresholds: {
                mode: ThresholdsMode.Absolute,
                steps: [
                  {
                    color: 'green',
                    value: 10,
                  },
                  {
                    color: 'red',
                    value: 80,
                  },
                ],
              },
            },
            overrides: [],
          },
          gridPos: {
            h: 8,
            w: 12,
            x: 0,
            y: 0,
          },
          libraryPanel: {
            name: 'Testing lib panel',
            uid: 'c46a6b49-de40-43b3-982c-1b5e1ec084a4',
          },
        },
      ],
    };

    const dashboardModel = new DashboardModel(dashboard, {});

    const exported = (await makeExportableV1(dashboardModel)) as DashboardJson;
    if ('error' in exported) {
      throw new Error('error should not be returned when making exportable json');
    }
    expect(exported.__elements!['c46a6b49-de40-43b3-982c-1b5e1ec084a4'].model.datasource.uid).toBe('${DS_GFDB}');
    expect(exported.__inputs![0].name).toBe('DS_GFDB');
  });

  it('If a panel queries has no datasource prop ignore it', async () => {
    const dashboard = {
      panels: [
        {
          id: 1,
          type: 'graph',
          datasource: {
            uid: 'other',
            type: 'other',
          },
          targets: [{ refId: 'A', a: 'A' }],
        },
      ],
    } as unknown as Dashboard;
    const dashboardModel = new DashboardModel(dashboard, undefined, {
      getVariablesFromState: () => [],
    });
    const exported: any = await makeExportableV1(dashboardModel);
    expect(exported.panels[0].datasource).toEqual({ uid: '${DS_OTHER}', type: 'other' });
    expect(exported.panels[0].targets[0].datasource).toEqual({ uid: '${DS_OTHER}', type: 'other' });
  });

  it('should not attempt to templateize datasource variable ref if they have already been templateized', async () => {
    const dashboard: Dashboard = {
      title: 'My dashboard',
      revision: 1,
      editable: false,
      graphTooltip: DashboardCursorSync.Off,
      schemaVersion: 1,
      timepicker: { hidden: true },
      timezone: '',
      panels: [
        {
          id: 1,
          type: 'timeseries',
          title: 'My panel title',
          gridPos: { x: 0, y: 0, w: 1, h: 1 },
          datasource: {
            type: 'prometheus',
            uid: '${ds_var}',
          },
        },
      ],
      templating: {
        list: [
          {
            current: {
              selected: false,
              text: 'my-prometheus-datasource',
              value: 'my-prometheus-datasource-uid',
            },
            hide: 0,
            includeAll: false,
            multi: false,
            name: 'ds_var',
            options: [],
            query: 'prometheus',
            refresh: 1,
            regex: '',
            skipUrlSync: false,
            type: 'datasource',
          },
          // query variable here uses the datasource variable that has already been templateized
          {
            name: 'query_var',
            datasource: { uid: '${ds_var}', type: 'prometheus' },
            type: 'query',
          },
        ],
      },
    };
    const dashboardModel = new DashboardModel(dashboard, undefined, {
      getVariablesFromState: () => dashboard.templating!.list! as TypedVariableModel[],
    });
    const exported = (await makeExportableV1(dashboardModel)) as DashboardJson;

    // @ts-ignore
    const queryVarDatasource = exported.templating?.list[1].datasource;
    expect(queryVarDatasource).toEqual({ uid: '${ds_var}', type: 'prometheus' });
  });

  describe('given dashboard with repeated panels', () => {
    let dash: any, exported: any;

    beforeEach((done) => {
      dash = {
        templating: {
          list: [
            {
              name: 'apps',
              type: 'query',
              datasource: { uid: 'gfdb', type: 'testdb' },
              current: { value: 'Asd', text: 'Asd' },
              options: [{ value: 'Asd', text: 'Asd' }],
            },
            {
              name: 'prefix',
              type: 'constant',
              current: { value: 'collectd', text: 'collectd' },
              options: [],
              query: 'collectd',
            },
            {
              name: 'ds',
              type: 'datasource',
              query: 'other2',
              current: { value: 'other2', text: 'other2' },
              options: [],
            },
            {
              name: 'adhoc',
              type: 'adhoc',
              datasource: { uid: 'gfdb', type: 'testdb' },
            },
          ],
        },
        annotations: {
          list: [
            {
              name: 'logs',
              datasource: 'gfdb',
            },
          ],
        },
        panels: [
          { id: 6, datasource: { uid: 'gfdb', type: 'testdb' }, type: 'graph' },
          { id: 7 },
          {
            id: 8,
            datasource: { uid: '-- Mixed --', type: 'mixed' },
            targets: [{ datasource: { uid: 'other', type: 'other' } }],
          },
          { id: 9, datasource: { uid: '$ds', type: 'other2' } },
          {
            id: 17,
            libraryPanel: {
              name: 'Library Panel 2',
              uid: 'ah8NqyDPs',
            },
          },
          {
            id: 2,
            repeat: 'apps',
            datasource: { uid: 'gfdb', type: 'testdb' },
            type: 'graph',
          },
          { id: 3, repeat: null, repeatPanelId: 2 },
          {
            id: 4,
            collapsed: true,
            panels: [
              { id: 10, datasource: { uid: 'gfdb', type: 'testdb' }, type: 'table' },
              { id: 11 },
              {
                id: 12,
                datasource: { uid: '-- Mixed --', type: 'mixed' },
                targets: [{ datasource: { uid: 'other', type: 'other' } }],
              },
              { id: 13, datasource: { uid: '$uid', type: 'other' } },
              {
                id: 14,
                repeat: 'apps',
                datasource: { uid: 'gfdb', type: 'testdb' },
                type: 'heatmap',
              },
              { id: 15, repeat: null, repeatPanelId: 14 },
              {
                id: 16,
                datasource: { uid: 'gfdb', type: 'testdb' },
                type: 'graph',
                libraryPanel: {
                  name: 'Library Panel',
                  uid: 'jL6MrxCMz',
                },
              },
            ],
          },
          {
            id: 5,
            targets: [{ scenarioId: 'random_walk', refId: 'A' }],
          },
        ],
      };

      config.buildInfo.version = '3.0.2';

      setPanelPluginMetas({
        graph: {
          id: 'graph',
          name: 'Graph',
          info: { version: '1.1.0' },
        } as PanelPluginMeta,
        table: {
          id: 'table',
          name: 'Table',
          info: { version: '1.1.1' },
        } as PanelPluginMeta,
        heatmap: {
          id: 'heatmap',
          name: 'Heatmap',
          info: { version: '1.1.2' },
        } as PanelPluginMeta,
      });

      dash = new DashboardModel(
        dash,
        {},
        {
          getVariablesFromState: () => dash.templating.list,
        }
      );

      // init library panels
      dash.getPanelById(17).initLibraryPanel({
        uid: 'ah8NqyDPs',
        name: 'Library Panel 2',
        model: {
          datasource: { type: 'other2', uid: '$ds' },
          targets: [{ refId: 'A', datasource: { type: 'other2', uid: '$ds' } }],
          type: 'graph',
        },
      });

      makeExportableV1(dash).then((clean) => {
        exported = clean;
        done();
      });
    });

    afterEach(() => {
      setPanelPluginMetas({});
    });

    it('should replace datasource refs', () => {
      const panel = exported.panels[0];
      expect(panel.datasource.uid).toBe('${DS_GFDB}');
    });

    it('should explicitly specify default datasources', () => {
      const panel = exported.panels[7];
      expect(exported.__inputs.some((ds: Record<string, string>) => ds.name === 'DS_GFDB')).toBeTruthy();
      expect(panel.datasource.uid).toBe('${DS_GFDB}');
      expect(panel.targets[0].datasource).toEqual({ type: 'testdb', uid: '${DS_GFDB}' });
    });

    it('should not include default datasource in __inputs unnecessarily', async () => {
      const testJson = {
        panels: [{ id: 1, datasource: { uid: 'other', type: 'other' }, type: 'graph' }],
      } as unknown as Dashboard;
      const testDash = new DashboardModel(testJson);
      const exportedJson: any = await makeExportableV1(testDash);
      expect(exportedJson.__inputs.some((ds: Record<string, string>) => ds.name === 'DS_GFDB')).toBeFalsy();
    });

    it('should replace datasource refs in collapsed row', () => {
      const panel = exported.panels[6].panels[0];
      expect(panel.datasource.uid).toBe('${DS_GFDB}');
    });

    it('should replace datasource in variable query', () => {
      expect(exported.templating.list[0].datasource.uid).toBe('${DS_GFDB}');
      expect(exported.templating.list[0].options.length).toBe(0);
      expect(exported.templating.list[0].current.value).toBe(undefined);
      expect(exported.templating.list[0].current.text).toBe(undefined);
    });

    it('should replace datasource in adhoc query', () => {
      expect(exported.templating.list[3].datasource.uid).toBe('${DS_GFDB}');
    });

    it('should replace datasource in annotation query', () => {
      expect(exported.annotations.list[1].datasource.uid).toBe('${DS_GFDB}');
    });

    it('should add datasource as input', () => {
      expect(exported.__inputs[0].name).toBe('DS_GFDB');
      expect(exported.__inputs[0].pluginId).toBe('testdb');
      expect(exported.__inputs[0].type).toBe('datasource');
    });

    it('should add datasource to required', () => {
      const require = find(exported.__requires, { name: 'TestDB' });
      expect(require.name).toBe('TestDB');
      expect(require.id).toBe('testdb');
      expect(require.type).toBe('datasource');
      expect(require.version).toBe('1.2.1');
    });

    it('should not add built in datasources to required', () => {
      const require = find(exported.__requires, { name: 'Mixed' });
      expect(require).toBe(undefined);
    });

    it('should add datasources used in mixed mode', () => {
      const require = find(exported.__requires, { name: 'OtherDB' });
      expect(require).not.toBe(undefined);
    });

    it('should add graph panel to required', () => {
      const require = find(exported.__requires, { name: 'Graph' });
      expect(require.name).toBe('Graph');
      expect(require.id).toBe('graph');
      expect(require.version).toBe('1.1.0');
    });

    it('should add table panel to required', () => {
      const require = find(exported.__requires, { name: 'Table' });
      expect(require.name).toBe('Table');
      expect(require.id).toBe('table');
      expect(require.version).toBe('1.1.1');
    });

    it('should add heatmap panel to required', () => {
      const require = find(exported.__requires, { name: 'Heatmap' });
      expect(require.name).toBe('Heatmap');
      expect(require.id).toBe('heatmap');
      expect(require.version).toBe('1.1.2');
    });

    it('should add grafana version', () => {
      const require = find(exported.__requires, { name: 'Grafana' });
      expect(require.type).toBe('grafana');
      expect(require.id).toBe('grafana');
      expect(require.version).toBe('3.0.2');
    });

    it('should add constant template variables as inputs', () => {
      const input = find(exported.__inputs, { name: 'VAR_PREFIX' });
      expect(input.type).toBe('constant');
      expect(input.label).toBe('prefix');
      expect(input.value).toBe('collectd');
    });

    it('should templatize constant variables', () => {
      const variable = find(exported.templating.list, { name: 'prefix' });
      expect(variable.query).toBe('${VAR_PREFIX}');
      expect(variable.current.text).toBe('${VAR_PREFIX}');
      expect(variable.current.value).toBe('${VAR_PREFIX}');
      expect(variable.options[0].text).toBe('${VAR_PREFIX}');
      expect(variable.options[0].value).toBe('${VAR_PREFIX}');
    });

    it('should add datasources only use via datasource variable to requires', () => {
      const require = find(exported.__requires, { name: 'OtherDB_2' });
      expect(require.id).toBe('other2');
    });

    it('should add library panels as elements', () => {
      const element: LibraryElementExport = exported.__elements['ah8NqyDPs'];
      expect(element.name).toBe('Library Panel 2');
      expect(element.kind).toBe(LibraryElementKind.Panel);
      expect(element.model).toEqual({
        datasource: { type: 'testdb', uid: '${DS_GFDB}' },
        targets: [
          {
            datasource: { type: 'testdb', uid: '${DS_GFDB}' },
            refId: 'A',
          },
        ],
        type: 'graph',
      });
    });

    it('should add library panels in collapsed rows as elements', () => {
      const element: LibraryElementExport = exported.__elements['jL6MrxCMz'];
      expect(element.name).toBe('Library Panel');
      expect(element.kind).toBe(LibraryElementKind.Panel);
      expect(element.model).toEqual({
        type: 'graph',
        datasource: {
          type: 'testdb',
          uid: '${DS_GFDB}',
        },
        targets: [
          {
            datasource: { type: 'testdb', uid: '${DS_GFDB}' },
            refId: 'A',
          },
        ],
      });
    });
  });

  describe('unresolvable datasource', () => {
    it('fails the export when the datasource cannot be resolved', async () => {
      const consoleSpy = jest.spyOn(console, 'error').mockImplementation(() => {});
      jest.mocked(getDataSourceInstance).mockRejectedValueOnce(new Error('Datasource missing-uid was not found'));

      const dashboard: Dashboard = {
        title: 'My dashboard',
        panels: [
          {
            id: 1,
            type: 'timeseries',
            title: 'Panel',
            datasource: { type: 'prometheus', uid: 'missing-uid' },
          },
        ],
      } as Dashboard;
      const dashboardModel = new DashboardModel(dashboard, undefined, {
        getVariablesFromState: () => [],
      });

      const exported = (await makeExportableV1(dashboardModel)) as { error: { message: string } };
      expect(JSON.parse(JSON.stringify(exported))).toEqual({
        error: { message: 'Datasource missing-uid was not found' },
      });
      expect(consoleSpy).toHaveBeenCalled();
      consoleSpy.mockRestore();
    });
  });
});

describe('dashboard exporter v2', () => {
  it('runs both datasources of a mixed panel after external export and provisioning reload', async () => {
    const schemaCopy: DashboardV2Spec = JSON.parse(JSON.stringify(handyTestingSchema));
    schemaCopy.elements = {
      'panel-1': buildPanelKind({
        id: 1,
        type: 'table',
        datasource: { type: 'mixed', uid: '-- Mixed --' },
        targets: [
          { refId: 'A', datasource: { type: 'testdb', uid: 'gfdb' } },
          { refId: 'B', datasource: { type: 'other', uid: 'other' } },
        ],
        transformations: [{ id: 'configFromData', options: { configRefId: 'B' } }],
      }),
    };

    const exported = await makeExportableV2(schemaCopy, true);
    const reloaded: DashboardV2Spec = JSON.parse(JSON.stringify(exported));
    const panel = reloaded.elements['panel-1'];
    if (panel.kind !== 'Panel') {
      throw new Error('Expected an exported panel');
    }
    expect(getPanelDataSource(panel)).toEqual({ type: 'mixed', uid: '-- Mixed --' });
    const queries = panel.spec.data.spec.queries.map(panelQueryKindToSceneQuery);
    expect(queries).toEqual([
      { refId: 'A', hide: false, datasource: { type: 'testdb' } },
      { refId: 'B', hide: false, datasource: { type: 'other' } },
    ]);

    const firstDatasource = new MockObservableDataSourceApi('TestDB', [{ data: ['table data'] }]);
    const secondDatasource = new MockObservableDataSourceApi('OtherDB', [{ data: ['mapping data'] }]);
    jest.mocked(getDataSourceInstance).mockResolvedValueOnce(firstDatasource).mockResolvedValueOnce(secondDatasource);
    setTemplateSrv(new TemplateSrv());
    const mixed = new MixedDatasource(stubs['mixed']);

    await expect(mixed.query(getQueryOptions({ targets: queries }))).toEmitValuesWith((results) => {
      expect(results.slice(0, -1).map((result) => result.data)).toEqual([['table data'], ['mapping data']]);
      expect(results.at(-1)).toEqual({ ...results[1], state: LoadingState.Done });
    });
    expect(getDataSourceInstance).toHaveBeenCalledWith({ type: 'testdb' }, {});
    expect(getDataSourceInstance).toHaveBeenCalledWith({ type: 'other' }, {});
  });

  it.each(['datasource', 'dashboard'])(
    'preserves a Dashboard query with group %s through export and reload',
    async (group) => {
      const schemaCopy: DashboardV2Spec = JSON.parse(JSON.stringify(handyTestingSchema));
      const sourcePanel = schemaCopy.elements['panel-1'];
      if (sourcePanel.kind !== 'Panel') {
        throw new Error('Expected a panel fixture');
      }
      sourcePanel.spec.data.spec.queries = [
        {
          kind: 'PanelQuery',
          spec: {
            refId: 'A',
            hidden: false,
            query: {
              kind: 'DataQuery',
              version: 'v0',
              group,
              datasource: { name: SHARED_DASHBOARD_QUERY },
              spec: { panelId: 8 },
            },
          },
        },
      ];

      const exported = await makeExportableV2(schemaCopy, true);
      const reloaded: DashboardV2Spec = JSON.parse(JSON.stringify(exported));
      const panel = reloaded.elements['panel-1'];
      if (panel.kind !== 'Panel') {
        throw new Error('Expected an exported panel');
      }
      expect(panel.spec.data.spec.queries[0].spec.query).toEqual({
        kind: 'DataQuery',
        version: 'v0',
        group,
        datasource: { name: '-- Dashboard --' },
        spec: { panelId: 8 },
      });
      expect(getPanelDataSource(panel)).toEqual({ type: 'datasource', uid: '-- Dashboard --' });
      expect(panelQueryKindToSceneQuery(panel.spec.data.spec.queries[0])).toEqual({
        refId: 'A',
        hide: false,
        datasource: { type: group, uid: '-- Dashboard --' },
        panelId: 8,
      });
    }
  );

  it('preserves Dashboard references in mixed queries while anonymizing other datasource instances', async () => {
    const schemaCopy: DashboardV2Spec = JSON.parse(JSON.stringify(handyTestingSchema));
    const panel = schemaCopy.elements['panel-1'];
    if (panel.kind !== 'Panel') {
      throw new Error('Expected a panel fixture');
    }
    const queries: DataQueryKind[] = [
      {
        kind: 'DataQuery',
        version: 'v0',
        group: 'datasource',
        datasource: { name: SHARED_DASHBOARD_QUERY },
        spec: { panelId: 8 },
      },
      {
        kind: 'DataQuery',
        version: 'v0',
        group: 'prometheus',
        datasource: { name: 'datasource1' },
        spec: { expr: 'up' },
      },
      {
        kind: 'DataQuery',
        version: 'v0',
        group: 'prometheus',
        datasource: { name: 'datasource2' },
        spec: { expr: 'up' },
      },
      {
        kind: 'DataQuery',
        version: 'v0',
        group: 'grafana',
        datasource: { name: 'grafana' },
        spec: { queryType: 'randomWalk' },
      },
    ];
    panel.spec.data.spec.queries = queries.map((query, i) => ({
      kind: 'PanelQuery',
      spec: { refId: String.fromCharCode(65 + i), hidden: false, query },
    }));

    const exported = await makeExportableV2(schemaCopy, true);
    const reloaded: DashboardV2Spec = JSON.parse(JSON.stringify(exported));
    const exportedPanel = reloaded.elements['panel-1'];
    if (exportedPanel.kind !== 'Panel') {
      throw new Error('Expected an exported panel');
    }
    expect(exportedPanel.spec.data.spec.queries.map(({ spec }) => spec.query)).toEqual([
      {
        kind: 'DataQuery',
        version: 'v0',
        group: 'datasource',
        datasource: { name: '-- Dashboard --' },
        spec: { panelId: 8 },
      },
      {
        kind: 'DataQuery',
        version: 'v0',
        group: 'prometheus',
        labels: { [ExportLabel]: 'prometheus-1', [ExportDatasourceName]: 'Production Prometheus' },
        spec: { expr: 'up' },
      },
      {
        kind: 'DataQuery',
        version: 'v0',
        group: 'prometheus',
        labels: { [ExportLabel]: 'prometheus-2', [ExportDatasourceName]: 'Staging Prometheus' },
        spec: { expr: 'up' },
      },
      {
        kind: 'DataQuery',
        version: 'v0',
        group: 'grafana',
        labels: { [ExportLabel]: 'grafana-1' },
        spec: { queryType: 'randomWalk' },
      },
    ]);
    expect(getPanelDataSource(exportedPanel)).toEqual({ type: 'mixed', uid: '-- Mixed --' });
  });

  it('preserves Dashboard references when inlining a library panel for external export', async () => {
    const libraryPanel = await getLibraryPanel('test-library-panel-uid', true);
    libraryPanel.model.datasource = { type: 'datasource', uid: SHARED_DASHBOARD_QUERY };
    libraryPanel.model.targets = [
      { refId: 'A', panelId: 8, datasource: { type: 'datasource', uid: SHARED_DASHBOARD_QUERY } },
    ];
    jest.mocked(getLibraryPanel).mockResolvedValueOnce(libraryPanel);
    const schemaCopy: DashboardV2Spec = JSON.parse(JSON.stringify(handyTestingSchema));
    schemaCopy.elements = {
      library: {
        kind: 'LibraryPanel',
        spec: {
          id: 123,
          title: 'Dashboard query',
          libraryPanel: { uid: 'test-library-panel-uid', name: 'Test Library Panel' },
        },
      },
    };

    const exported = await makeExportableV2(schemaCopy, true);
    const reloaded: DashboardV2Spec = JSON.parse(JSON.stringify(exported));
    const panel = reloaded.elements.library;
    expect(panel.kind).toBe('Panel');
    if (panel.kind !== 'Panel') {
      throw new Error('Expected an inlined library panel');
    }
    expect(panel.spec.id).toBe(123);
    expect(panel.spec.data.spec.queries[0].spec.query).toMatchObject({
      group: 'datasource',
      datasource: { name: '-- Dashboard --' },
      spec: { panelId: 8 },
    });
    expect(panel.spec.data.spec.queries[0].spec.query.labels).toBeUndefined();
    expect(getPanelDataSource(panel)).toEqual({ type: 'datasource', uid: '-- Dashboard --' });
  });

  const setup = async () => {
    // Making a deep copy here because original JSON is mutated by the exporter
    const schemaCopy = JSON.parse(JSON.stringify(handyTestingSchema));

    // add a panel that uses a datasource variable
    schemaCopy.elements['panel-using-datasource-var'] = {
      kind: 'Panel',
      spec: {
        data: {
          kind: 'QueryGroup',
          spec: {
            queries: [
              {
                kind: 'PanelQuery',
                spec: {
                  hidden: false,
                  query: {
                    datasource: {
                      name: '${datasourceVar}',
                    },
                    group: 'prometheus',
                    spec: {
                      editorMode: 'builder',
                      expr: 'go_goroutines{job="prometheus"}',
                      includeNullMetadata: true,
                      legendFormat: '__auto',
                      range: true,
                    },
                  },
                  refId: 'A',
                },
              },
            ],
          },
        },
      },
    };

    const dashboard = await makeExportableV2(schemaCopy);
    if (typeof dashboard === 'object' && 'error' in dashboard) {
      throw dashboard.error;
    }
    return { dashboard, originalSchema: handyTestingSchema };
  };

  it('should replace datasource in a query variable', async () => {
    const { dashboard } = await setup();
    const variable = dashboard.variables[0] as QueryVariableKind;
    expect(variable.spec.query.datasource?.name).toBeUndefined();
  });

  it('do not expose datasource name and id in datasource variable', async () => {
    const { dashboard } = await setup();
    const variable = dashboard.variables[2] as DatasourceVariableKind;
    expect(variable.kind).toBe('DatasourceVariable');
    expect(variable.spec.current).toEqual({ text: '', value: '' });
  });

  it('should replace datasource in annotation query', async () => {
    const { dashboard } = await setup();
    const annotationQuery = dashboard.annotations[0];

    expect(annotationQuery.spec.query?.datasource?.name).toBeUndefined();
  });

  it('should assign export labels to data queries during export', async () => {
    const { dashboard } = await setup();

    const panel = dashboard.elements['panel-1'];
    if (panel.kind !== 'Panel') {
      throw new Error('Panel should be a Panel');
    }
    const panelQuery = panel.spec.data.spec.queries[0];
    expect(panelQuery.spec.query.labels?.[ExportLabel]).toBe('prometheus-1');

    const queryVariable = dashboard.variables.find(
      (variable) => variable.kind === 'QueryVariable'
    ) as QueryVariableKind;
    expect(queryVariable.spec.query.labels?.[ExportLabel]).toBe('prometheus-1');

    // panel-using-datasource-var keeps $datasourceVar but is also labeled (prometheus-2)
    // when the variable's current UID differs from other prometheus datasources.
    const dsVarPanel = dashboard.elements['panel-using-datasource-var'];
    if (dsVarPanel.kind !== 'Panel') {
      throw new Error('Panel should be a Panel');
    }
    expect(dsVarPanel.spec.data.spec.queries[0].spec.query.labels?.[ExportLabel]).toBe('prometheus-2');

    const groupByVariable = dashboard.variables.find(
      (variable) => variable.kind === 'GroupByVariable'
    ) as GroupByVariableKind;
    expect(groupByVariable.labels?.[ExportLabel]).toBe('prometheus-3');

    const adhocVariable = dashboard.variables.find(
      (variable) => variable.kind === 'AdhocVariable'
    ) as AdhocVariableKind;
    expect(adhocVariable.labels?.[ExportLabel]).toBe('prometheus-4');

    const annotationQuery = dashboard.annotations[0];
    expect(annotationQuery.spec.query.labels?.[ExportLabel]).toBe('prometheus-5');
  });

  it('should assign the original datasource name as an export label during export', async () => {
    const { dashboard } = await setup();

    const panel = dashboard.elements['panel-1'];
    if (panel.kind !== 'Panel') {
      throw new Error('Panel should be a Panel');
    }
    const panelQuery = panel.spec.data.spec.queries[0];
    expect(panelQuery.spec.query.labels?.[ExportDatasourceName]).toBe('Production Prometheus');

    const queryVariable = dashboard.variables.find(
      (variable) => variable.kind === 'QueryVariable'
    ) as QueryVariableKind;
    expect(queryVariable.spec.query.labels?.[ExportDatasourceName]).toBe('Production Prometheus');

    const groupByVariable = dashboard.variables.find(
      (variable) => variable.kind === 'GroupByVariable'
    ) as GroupByVariableKind;
    expect(groupByVariable.labels?.[ExportDatasourceName]).toBe('Staging Prometheus');

    const adhocVariable = dashboard.variables.find(
      (variable) => variable.kind === 'AdhocVariable'
    ) as AdhocVariableKind;
    expect(adhocVariable.labels?.[ExportDatasourceName]).toBe('Dev Prometheus');

    const annotationQuery = dashboard.annotations[0];
    expect(annotationQuery.spec.query.labels?.[ExportDatasourceName]).toBe('Annotations Prometheus');
  });

  it('should not remove datasource ref from panel that uses a datasource variable', async () => {
    const { dashboard } = await setup();
    const panel = dashboard.elements['panel-using-datasource-var'];

    if (panel.kind !== 'Panel') {
      throw new Error('Panel should be a Panel');
    }
    expect(panel.spec.data.spec.queries[0].spec.query.datasource?.name).toBe('${datasourceVar}');
    expect(panel.spec.data.spec.queries[0].spec.query.group).toBe('prometheus');
    expect(panel.spec.data.spec.queries[0].spec.query.labels?.[ExportLabel]).toBeDefined();
  });

  it('should convert library panels to inline panels when sharing externally', async () => {
    const setupWithLibraryPanel = async (isSharingExternally: boolean) => {
      const schemaCopy = JSON.parse(JSON.stringify(handyTestingSchema));

      // Add a library panel to test conversion
      schemaCopy.elements['test-library-panel'] = {
        kind: 'LibraryPanel',
        spec: {
          id: 123,
          title: 'Test Library Panel',
          libraryPanel: {
            uid: 'test-library-panel-uid',
            name: 'Test Library Panel',
          },
        },
      };

      // Handle makeExportableV2 union return type: DashboardV2Spec | { error: unknown }
      const dashboard = await makeExportableV2(schemaCopy, isSharingExternally);
      if (typeof dashboard === 'object' && 'error' in dashboard) {
        throw dashboard.error;
      }
      return { dashboard, originalSchema: schemaCopy };
    };

    const { dashboard } = await setupWithLibraryPanel(true); // isSharingExternally = true

    // Library panel should be converted to inline panel
    const convertedPanel = dashboard.elements['test-library-panel'] as PanelKind;
    expect(convertedPanel.kind).toBe('Panel');
    expect(convertedPanel.spec.id).toBe(123);

    // Check that the panel was properly converted
    expect(convertedPanel.spec.data.spec.queries[0].spec.query.kind).toBe('DataQuery');
    expect(convertedPanel.spec.data.spec.queries[0].spec.refId).toBe('A');
  });

  it('should keep library panels as-is when not sharing externally', async () => {
    const setupWithLibraryPanel = async (isSharingExternally: boolean) => {
      const schemaCopy = JSON.parse(JSON.stringify(handyTestingSchema));

      // Add a library panel
      schemaCopy.elements['test-library-panel'] = {
        kind: 'LibraryPanel',
        spec: {
          id: 124,
          title: 'Test Library Panel',
          libraryPanel: {
            uid: 'abc-123',
            name: 'Testing lib panel 1',
          },
        },
      };

      // Handle makeExportableV2 union return type: DashboardV2Spec | { error: unknown }
      const dashboard = await makeExportableV2(schemaCopy, isSharingExternally);
      if (typeof dashboard === 'object' && 'error' in dashboard) {
        throw dashboard.error;
      }
      return { dashboard, originalSchema: schemaCopy };
    };

    const { dashboard } = await setupWithLibraryPanel(false); // isSharingExternally = false

    // Library panel should remain as library panel
    const libraryPanel = dashboard.elements['test-library-panel'];
    expect(libraryPanel.kind).toBe('LibraryPanel');
    expect((libraryPanel as LibraryPanelKind).spec.libraryPanel.uid).toBe('abc-123');
  });

  it('should handle library panel conversion errors gracefully', async () => {
    // Mock console.error to avoid Jest warnings
    const consoleSpy = jest.spyOn(console, 'error').mockImplementation(() => {});

    const setupWithInvalidLibraryPanel = async () => {
      const schemaCopy = JSON.parse(JSON.stringify(handyTestingSchema));

      // Add a library panel with invalid uid that will cause getLibraryPanel to fail
      schemaCopy.elements['invalid-library-panel'] = {
        kind: 'LibraryPanel',
        spec: {
          id: 125,
          title: 'Invalid Library Panel',
          libraryPanel: {
            uid: 'invalid-uid',
            name: 'Invalid Library Panel',
          },
        },
      };

      // Handle makeExportableV2 union return type: DashboardV2Spec | { error: unknown }
      const dashboard = await makeExportableV2(schemaCopy, true); // isSharingExternally = true
      if (typeof dashboard === 'object' && 'error' in dashboard) {
        throw dashboard.error;
      }

      return { dashboard, originalSchema: schemaCopy };
    };

    const { dashboard } = await setupWithInvalidLibraryPanel();

    // Should return a placeholder panel
    const placeholderPanel = dashboard.elements['invalid-library-panel'];
    expect(placeholderPanel.kind).toBe('Panel');
    expect((placeholderPanel as PanelKind).spec.id).toBe(125);
    expect((placeholderPanel as PanelKind).spec.title).toBe('Invalid Library Panel');
    expect((placeholderPanel as PanelKind).spec.vizConfig.kind).toBe('VizConfig');
    expect((placeholderPanel as PanelKind).spec.vizConfig.group).toBe('text');

    // Verify console.error was called
    expect(consoleSpy).toHaveBeenCalledWith('Failed to load library panel invalid-uid:', expect.any(Error));

    // Restore console.error
    consoleSpy.mockRestore();
  });

  describe('section variables', () => {
    const makeSectionQueryVariable = (name: string, datasourceUid: string): QueryVariableKind => ({
      kind: 'QueryVariable',
      spec: {
        name,
        query: {
          kind: 'DataQuery',
          version: 'v0',
          group: 'prometheus',
          datasource: { name: datasourceUid },
          spec: { expr: 'up' },
        },
        current: { text: 'a', value: 'a' },
        options: [{ text: 'a', value: 'a' }],
        hide: 'dontHide',
        skipUrlSync: false,
        multi: false,
        includeAll: false,
        allowCustomValue: false,
        regex: '',
        refresh: 'never',
        sort: 'disabled',
      },
    });

    const makeSectionDatasourceVariable = (name: string): DatasourceVariableKind => ({
      kind: 'DatasourceVariable',
      spec: {
        name,
        pluginId: 'prometheus',
        current: { text: 'Production Prometheus', value: 'datasource1' },
        options: [],
        hide: 'dontHide',
        skipUrlSync: false,
        multi: false,
        includeAll: false,
        allowCustomValue: false,
        refresh: 'never',
        regex: '',
      },
    });

    it('processes row QueryVariable and DatasourceVariable', async () => {
      const schemaCopy = JSON.parse(JSON.stringify(handyTestingSchema));
      schemaCopy.layout = {
        kind: 'RowsLayout',
        spec: {
          rows: [
            {
              kind: 'RowsLayoutRow',
              spec: {
                title: 'Row 1',
                layout: { kind: 'GridLayout', spec: { items: [] } },
                variables: [
                  makeSectionQueryVariable('rowQuery', 'datasource1'),
                  makeSectionDatasourceVariable('rowDsVar'),
                ],
              },
            },
          ],
        },
      };

      const dashboard = await makeExportableV2(schemaCopy);
      if (typeof dashboard === 'object' && 'error' in dashboard) {
        throw dashboard.error;
      }

      expect(dashboard.layout.kind).toBe('RowsLayout');
      if (dashboard.layout.kind !== 'RowsLayout') {
        return;
      }
      const sectionVars = dashboard.layout.spec.rows[0].spec.variables ?? [];
      const queryVar = sectionVars.find((v) => v.kind === 'QueryVariable') as QueryVariableKind;
      const dsVar = sectionVars.find((v) => v.kind === 'DatasourceVariable') as DatasourceVariableKind;

      expect(queryVar.spec.query.datasource?.name).toBeUndefined();
      expect(queryVar.spec.query.labels?.[ExportLabel]).toBeDefined();
      expect(queryVar.spec.current).toEqual({ text: '', value: '' });
      expect(queryVar.spec.options).toEqual([]);
      expect(dsVar.spec.current).toEqual({ text: '', value: '' });
    });

    it('processes nested tab QueryVariable', async () => {
      const schemaCopy = JSON.parse(JSON.stringify(handyTestingSchema));
      schemaCopy.layout = {
        kind: 'TabsLayout',
        spec: {
          tabs: [
            {
              kind: 'TabsLayoutTab',
              spec: {
                title: 'Tab 1',
                layout: {
                  kind: 'RowsLayout',
                  spec: {
                    rows: [
                      {
                        kind: 'RowsLayoutRow',
                        spec: {
                          title: 'Nested row',
                          layout: { kind: 'GridLayout', spec: { items: [] } },
                          variables: [makeSectionQueryVariable('nestedQuery', 'datasource2')],
                        },
                      },
                    ],
                  },
                },
                variables: [makeSectionQueryVariable('tabQuery', 'datasource1')],
              },
            },
          ],
        },
      };

      const dashboard = await makeExportableV2(schemaCopy);
      if (typeof dashboard === 'object' && 'error' in dashboard) {
        throw dashboard.error;
      }

      expect(dashboard.layout.kind).toBe('TabsLayout');
      if (dashboard.layout.kind !== 'TabsLayout') {
        return;
      }
      const tabVars = dashboard.layout.spec.tabs[0].spec.variables ?? [];
      const tabQuery = tabVars[0] as QueryVariableKind;
      expect(tabQuery.spec.query.datasource?.name).toBeUndefined();
      expect(tabQuery.spec.query.labels?.[ExportLabel]).toBeDefined();

      const nestedRows = dashboard.layout.spec.tabs[0].spec.layout;
      expect(nestedRows.kind).toBe('RowsLayout');
      if (nestedRows.kind !== 'RowsLayout') {
        return;
      }
      const nestedQuery = nestedRows.spec.rows[0].spec.variables?.[0] as QueryVariableKind;
      expect(nestedQuery.spec.query.datasource?.name).toBeUndefined();
      expect(nestedQuery.spec.query.labels?.[ExportLabel]).toBeDefined();
    });

    it('keeps panel datasource ref when it uses a section DatasourceVariable', async () => {
      const schemaCopy = JSON.parse(JSON.stringify(handyTestingSchema));
      // Remove top-level datasourceVar so the panel only matches the section-scoped one
      schemaCopy.variables = schemaCopy.variables.filter(
        (v: { kind: string; spec: { name: string } }) =>
          !(v.kind === 'DatasourceVariable' && v.spec.name === 'datasourceVar')
      );
      schemaCopy.layout = {
        kind: 'RowsLayout',
        spec: {
          rows: [
            {
              kind: 'RowsLayoutRow',
              spec: {
                title: 'Row 1',
                layout: { kind: 'GridLayout', spec: { items: [] } },
                variables: [makeSectionDatasourceVariable('sectionDs')],
              },
            },
          ],
        },
      };
      schemaCopy.elements['panel-using-section-ds'] = {
        kind: 'Panel',
        spec: {
          data: {
            kind: 'QueryGroup',
            spec: {
              queries: [
                {
                  kind: 'PanelQuery',
                  spec: {
                    hidden: false,
                    query: {
                      datasource: { name: '${sectionDs}' },
                      group: 'prometheus',
                      spec: { expr: 'up' },
                    },
                    refId: 'A',
                  },
                },
              ],
            },
          },
        },
      };

      const dashboard = await makeExportableV2(schemaCopy);
      if (typeof dashboard === 'object' && 'error' in dashboard) {
        throw dashboard.error;
      }

      const panel = dashboard.elements['panel-using-section-ds'];
      if (panel.kind !== 'Panel') {
        throw new Error('Panel should be a Panel');
      }
      const query = panel.spec.data.spec.queries[0].spec.query;
      // Keep $var ref, but attach export labels so external import can show a picker.
      expect(query.datasource?.name).toBe('${sectionDs}');
      expect(query.labels?.[ExportLabel]).toBeDefined();
    });
  });
});

function getStubInstanceSettings(v: string | DataSourceRef): DataSourceInstanceSettings {
  let key = (v as DataSourceRef)?.type ?? v;
  return stubs[(key as string) ?? 'gfdb'] ?? stubs['gfdb'];
}

// Stub responses
const stubs: { [key: string]: DataSourceInstanceSettings } = {};
stubs['gfdb'] = {
  name: 'gfdb',
  meta: { id: 'testdb', info: { version: '1.2.1' }, name: 'TestDB' },
} as DataSourceInstanceSettings;

stubs['other'] = {
  name: 'other',
  meta: { id: 'other', info: { version: '1.2.1' }, name: 'OtherDB' },
} as DataSourceInstanceSettings;

stubs['other2'] = {
  name: 'other2',
  meta: { id: 'other2', info: { version: '1.2.1' }, name: 'OtherDB_2' },
} as DataSourceInstanceSettings;

stubs['mixed'] = {
  name: 'mixed',
  meta: {
    id: 'mixed',
    info: { version: '1.2.1' },
    name: 'Mixed',
    builtIn: true,
  },
} as DataSourceInstanceSettings;

stubs['grafana'] = {
  name: '-- Grafana --',
  meta: {
    id: 'grafana',
    info: { version: '1.2.1' },
    name: 'grafana',
    builtIn: true,
  },
} as DataSourceInstanceSettings;

// Stubs used by v2 schema fixtures — each datasource UID maps to a distinct display name
// so we can assert that the original name is preserved through export.
stubs['datasource1'] = {
  name: 'Production Prometheus',
  meta: { id: 'prometheus', info: { version: '1.2.1' }, name: 'Prometheus' },
} as DataSourceInstanceSettings;

stubs['datasource2'] = {
  name: 'Staging Prometheus',
  meta: { id: 'prometheus', info: { version: '1.2.1' }, name: 'Prometheus' },
} as DataSourceInstanceSettings;

stubs['datasource3'] = {
  name: 'Dev Prometheus',
  meta: { id: 'prometheus', info: { version: '1.2.1' }, name: 'Prometheus' },
} as DataSourceInstanceSettings;

stubs['uid'] = {
  name: 'Annotations Prometheus',
  meta: { id: 'grafana-testdata-datasource', info: { version: '1.2.1' }, name: 'TestData' },
} as DataSourceInstanceSettings;
