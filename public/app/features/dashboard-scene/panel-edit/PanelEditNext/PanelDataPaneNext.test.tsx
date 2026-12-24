import {
  type DataSourceApi,
  type DataSourceInstanceSettings,
  type DataTransformerConfig,
  getDataSourceRef,
  LoadingState,
  PluginType,
  type ScopedVars,
} from '@grafana/data';
import { config, reportInteraction } from '@grafana/runtime';
import {
  SceneDataTransformer,
  sceneGraph,
  type SceneObjectRef,
  type SceneQueryRunner,
  type VizPanel,
} from '@grafana/scenes';
import { type DataQuery, type DataSourceRef } from '@grafana/schema';
import { getLastUsedDatasourceFromStorage } from 'app/features/dashboard/utils/dashboard';
import { storeLastUsedDataSourceInLocalStorage } from 'app/features/datasources/components/picker/utils';

import { PanelTimeRange, type PanelTimeRangeState } from '../../scene/panel-timerange/PanelTimeRange';

import { PanelDataPaneNext } from './PanelDataPaneNext';

const mockGetInstanceSettings = jest.fn();
const mockGetDataSourceInstance = jest.fn();
const mockVariables: { scope?: unknown; values: Record<string, string | string[]> } = { values: {} };
const mockTemplateReplace = jest.fn(
  (target: string, scopedVars: ScopedVars, format?: (value: string | string[]) => string) =>
    target.replace(/\$\{([\w:]+)\}|\$(\w+)/g, (match, braced, plain) => {
      const value = mockVariables.values[braced ?? plain];
      const inScope = scopedVars.__sceneObject?.value.valueOf() === mockVariables.scope;
      if (value === undefined || !inScope) {
        return match;
      }
      return format ? format(value) : [value].flat().join(',');
    })
);

jest.mock('@grafana/runtime', () => ({
  ...jest.requireActual('@grafana/runtime'),
  reportInteraction: jest.fn(),
  getDataSourceInstance: (ref?: unknown, scopedVars?: unknown) => mockGetDataSourceInstance(ref, scopedVars),
  getDataSourceInstanceSettings: (ref?: unknown, scopedVars?: unknown) => mockGetInstanceSettings(ref, scopedVars),
  getTemplateSrv: () => ({ replace: mockTemplateReplace }),
}));

jest.mock('app/features/dashboard/utils/dashboard', () => ({
  ...jest.requireActual('app/features/dashboard/utils/dashboard'),
  getLastUsedDatasourceFromStorage: jest.fn(),
}));

jest.mock('app/features/datasources/components/picker/utils', () => ({
  ...jest.requireActual('app/features/datasources/components/picker/utils'),
  storeLastUsedDataSourceInLocalStorage: jest.fn(),
}));
// Mutable state object for the mock queryRunner
const mockQueryRunnerState: {
  datasource: { uid: string; type: string } | undefined;
  queries: unknown[];
  maxDataPoints: number | undefined;
  minInterval: string | undefined;
  cacheTimeout: string | undefined;
  queryCachingTTL: number | undefined;
} = {
  datasource: undefined,
  queries: [],
  maxDataPoints: undefined,
  minInterval: undefined,
  cacheTimeout: undefined,
  queryCachingTTL: undefined,
};

// Mock getQueryRunnerFor to return our mock queryRunner
const mockQueryRunner = {
  get state() {
    return mockQueryRunnerState;
  },
  setState: jest.fn(),
  cancelQuery: jest.fn(),
  runQueries: jest.fn(),
  // onActivate subscribes to datasource changes; return an unsubscribable so activation works.
  subscribeToState: jest.fn().mockReturnValue({ unsubscribe: jest.fn() }),
} as unknown as SceneQueryRunner;

// Mockable getDashboardSceneFor for localStorage tests
const mockGetDashboardSceneFor = jest.fn();

jest.mock('../../utils/getQueryRunnerFor', () => ({
  getQueryRunnerFor: () => mockQueryRunner,
}));

jest.mock('../../utils/utils', () =>
  jest.requireActual('test/helpers/partialMock').partialMock(jest.requireActual('../../utils/utils'), {
    getDashboardSceneFor: (sceneObject: unknown) => mockGetDashboardSceneFor(sceneObject),
  })
);

// Mock sceneGraph.getTimeRange
jest.spyOn(sceneGraph, 'getTimeRange').mockReturnValue({} as ReturnType<typeof sceneGraph.getTimeRange>);

jest.mock('@grafana/data', () => ({
  ...jest.requireActual('@grafana/data'),
  store: {
    exists: jest.fn(),
    get: jest.fn(),
    getObject: jest.fn((_key, defaultValue) => defaultValue),
    setObject: jest.fn(),
    delete: jest.fn(),
  },
}));

describe('PanelDataPaneNext', () => {
  let dataPane: PanelDataPaneNext;
  let mockPanel: VizPanel;

  beforeEach(() => {
    jest.clearAllMocks();
    jest
      .mocked(getLastUsedDatasourceFromStorage)
      .mockReset()
      .mockImplementation(
        jest.requireActual('app/features/dashboard/utils/dashboard').getLastUsedDatasourceFromStorage
      );
    jest
      .mocked(storeLastUsedDataSourceInLocalStorage)
      .mockReset()
      .mockImplementation(
        jest.requireActual('app/features/datasources/components/picker/utils').storeLastUsedDataSourceInLocalStorage
      );

    // Default getDashboardSceneFor to throw (tests that need it should mock it explicitly)
    mockGetDashboardSceneFor.mockImplementation(() => {
      throw new Error('getDashboardSceneFor called but not mocked for this test');
    });

    const panelState: { title: string; $timeRange: unknown } = { title: 'Test Panel', $timeRange: undefined };
    mockPanel = {
      get state() {
        return panelState;
      },
      // Propagate setState so live state reads in onQueryOptionsChange see real values.
      setState: jest.fn().mockImplementation((update: Partial<typeof panelState>) => {
        Object.assign(panelState, update);
      }),
    } as unknown as VizPanel;

    const mockPanelRef = {
      resolve: () => mockPanel,
    } as SceneObjectRef<VizPanel>;

    dataPane = new PanelDataPaneNext({
      panelRef: mockPanelRef,
    });

    // Reset mock queryRunner state
    Object.assign(mockQueryRunnerState, {
      datasource: undefined,
      queries: [],
      maxDataPoints: undefined,
      minInterval: undefined,
      cacheTimeout: undefined,
      queryCachingTTL: undefined,
    });
  });

  describe('onQueryOptionsChange', () => {
    describe('max data points and min interval', () => {
      it('should update maxDataPoints on SceneQueryRunner', () => {
        dataPane.onQueryOptionsChange({
          dataSource: { type: 'test', uid: 'test' },
          queries: [],
          maxDataPoints: 500,
        });

        expect(mockQueryRunner.setState).toHaveBeenCalledWith(
          expect.objectContaining({
            maxDataPoints: 500,
          })
        );
        expect(mockQueryRunner.runQueries).toHaveBeenCalled();
      });

      it('should update minInterval on SceneQueryRunner', () => {
        dataPane.onQueryOptionsChange({
          dataSource: { type: 'test', uid: 'test' },
          queries: [],
          minInterval: '10s',
        });

        expect(mockQueryRunner.setState).toHaveBeenCalledWith(
          expect.objectContaining({
            minInterval: '10s',
          })
        );
        expect(mockQueryRunner.runQueries).toHaveBeenCalled();
      });

      it('should clear maxDataPoints when set to null', () => {
        mockQueryRunnerState.maxDataPoints = 500;

        dataPane.onQueryOptionsChange({
          dataSource: { type: 'test', uid: 'test' },
          queries: [],
          maxDataPoints: null,
        });

        expect(mockQueryRunner.setState).toHaveBeenCalledWith(
          expect.objectContaining({
            maxDataPoints: undefined,
          })
        );
      });

      it('should clear minInterval when set to null', () => {
        mockQueryRunnerState.minInterval = '10s';

        dataPane.onQueryOptionsChange({
          dataSource: { type: 'test', uid: 'test' },
          queries: [],
          minInterval: null,
        });

        expect(mockQueryRunner.setState).toHaveBeenCalledWith(
          expect.objectContaining({
            minInterval: undefined,
          })
        );
      });
    });

    describe('time overrides', () => {
      it('should create PanelTimeRange when timeRange.from is set', () => {
        dataPane.onQueryOptionsChange({
          dataSource: { type: 'test', uid: 'test' },
          queries: [],
          timeRange: { from: '1h' },
        });

        expect(mockPanel.setState).toHaveBeenCalledWith(
          expect.objectContaining({
            $timeRange: expect.any(PanelTimeRange),
          })
        );

        const panelSetStateCall = (mockPanel.setState as jest.Mock).mock.calls[0][0];
        expect((panelSetStateCall.$timeRange.state as PanelTimeRangeState).timeFrom).toBe('1h');
      });

      it('should create PanelTimeRange when timeRange.shift is set', () => {
        dataPane.onQueryOptionsChange({
          dataSource: { type: 'test', uid: 'test' },
          queries: [],
          timeRange: { shift: '2h' },
        });

        expect(mockPanel.setState).toHaveBeenCalledWith(
          expect.objectContaining({
            $timeRange: expect.any(PanelTimeRange),
          })
        );

        const panelSetStateCall = (mockPanel.setState as jest.Mock).mock.calls[0][0];
        expect((panelSetStateCall.$timeRange.state as PanelTimeRangeState).timeShift).toBe('2h');
      });

      it('should remove PanelTimeRange when time options are cleared', () => {
        // First set a time range
        dataPane.onQueryOptionsChange({
          dataSource: { type: 'test', uid: 'test' },
          queries: [],
          timeRange: { from: '1h' },
        });

        // Then clear it
        dataPane.onQueryOptionsChange({
          dataSource: { type: 'test', uid: 'test' },
          queries: [],
          timeRange: { from: undefined, shift: undefined },
        });

        const lastCall = (mockPanel.setState as jest.Mock).mock.calls.at(-1)[0];
        expect(lastCall.$timeRange).toBeUndefined();
      });

      it('should preserve compareWith when updating other query options', () => {
        mockPanel.setState({ $timeRange: new PanelTimeRange({ compareWith: '1d' }) });

        dataPane.onQueryOptionsChange({
          dataSource: { type: 'test', uid: 'test' },
          queries: [],
          maxDataPoints: 100,
          timeRange: { from: undefined, shift: undefined },
        });

        const lastCall = (mockPanel.setState as jest.Mock).mock.calls.at(-1)[0];
        expect(lastCall.$timeRange).toBeInstanceOf(PanelTimeRange);
        expect((lastCall.$timeRange.state as PanelTimeRangeState).compareWith).toBe('1d');
      });

      it('should set hideTimeOverride on PanelTimeRange', () => {
        dataPane.onQueryOptionsChange({
          dataSource: { type: 'test', uid: 'test' },
          queries: [],
          timeRange: { from: '1h', hide: true },
        });

        const panelSetStateCall = (mockPanel.setState as jest.Mock).mock.calls[0][0];
        expect((panelSetStateCall.$timeRange.state as PanelTimeRangeState).hideTimeOverride).toBe(true);
      });
    });

    describe('caching options', () => {
      it('should update cacheTimeout', () => {
        dataPane.onQueryOptionsChange({
          dataSource: { type: 'test', uid: 'test' },
          queries: [],
          cacheTimeout: '60',
        });

        expect(mockQueryRunner.setState).toHaveBeenCalledWith(
          expect.objectContaining({
            cacheTimeout: '60',
          })
        );
      });

      it('should update queryCachingTTL', () => {
        dataPane.onQueryOptionsChange({
          dataSource: { type: 'test', uid: 'test' },
          queries: [],
          queryCachingTTL: 300000,
        });

        expect(mockQueryRunner.setState).toHaveBeenCalledWith(
          expect.objectContaining({
            queryCachingTTL: 300000,
          })
        );
      });
    });

    it('should call runQueries', () => {
      dataPane.onQueryOptionsChange({
        dataSource: { type: 'test', uid: 'test' },
        queries: [],
        maxDataPoints: 100,
        minInterval: '5s',
        timeRange: { from: '1h' },
      });

      expect(mockQueryRunner.runQueries).toHaveBeenCalledTimes(1);
    });
  });

  describe('transformations', () => {
    const mockTransformations: DataTransformerConfig[] = [
      { id: 'organize', options: {} },
      { id: 'reduce', options: {} },
      { id: 'filter', options: {} },
    ];

    let mockTransformer: SceneDataTransformer;

    beforeEach(() => {
      mockTransformer = new SceneDataTransformer({
        transformations: mockTransformations,
        $data: mockQueryRunner,
      });

      jest.spyOn(mockTransformer, 'setState');
      mockPanel.state.$data = mockTransformer;
    });

    describe('addTransformation', () => {
      it('should append a transformation to the end by default', () => {
        jest.spyOn(mockTransformer, 'reprocessTransformations').mockImplementation(() => {});

        dataPane.addTransformation('seriesToColumns');

        expect(mockTransformer.setState).toHaveBeenCalledWith({
          transformations: [
            { id: 'organize', options: {} },
            { id: 'reduce', options: {} },
            { id: 'filter', options: {} },
            { id: 'seriesToColumns', options: {} },
          ],
        });
        expect(mockTransformer.reprocessTransformations).toHaveBeenCalled();
      });

      it('should insert a transformation after a specific index', () => {
        jest.spyOn(mockTransformer, 'reprocessTransformations').mockImplementation(() => {});

        dataPane.addTransformation('seriesToColumns', 0);

        expect(mockTransformer.setState).toHaveBeenCalledWith({
          transformations: [
            { id: 'organize', options: {} },
            { id: 'seriesToColumns', options: {} },
            { id: 'reduce', options: {} },
            { id: 'filter', options: {} },
          ],
        });
      });

      it('should not throw when $data is not SceneDataTransformer', () => {
        mockPanel.state.$data = undefined;
        expect(() => dataPane.addTransformation('seriesToColumns')).not.toThrow();
      });
    });

    describe('reorderTransformations', () => {
      it('should update transformations and reprocess when $data is SceneDataTransformer', () => {
        jest.spyOn(mockTransformer, 'reprocessTransformations').mockImplementation(() => {});

        const newOrder: DataTransformerConfig[] = [
          { id: 'reduce', options: {} },
          { id: 'organize', options: {} },
        ];

        dataPane.reorderTransformations(newOrder);

        expect(mockTransformer.setState).toHaveBeenCalledWith({ transformations: newOrder });
        expect(mockTransformer.reprocessTransformations).toHaveBeenCalled();
      });

      it('should not throw when $data is not SceneDataTransformer', () => {
        mockPanel.state.$data = undefined;
        const newOrder: DataTransformerConfig[] = [{ id: 'reduce', options: {} }];

        expect(() => dataPane.reorderTransformations(newOrder)).not.toThrow();
      });
    });

    describe('deleteTransformation', () => {
      it('should delete a transformation', () => {
        dataPane.deleteTransformation(1);

        expect(mockTransformer.setState).toHaveBeenCalledWith({
          transformations: [
            { id: 'organize', options: {} },
            { id: 'filter', options: {} },
          ],
        });
        expect(mockQueryRunner.runQueries).toHaveBeenCalled();
      });

      it('should not delete a transformation if the index is out of bounds', () => {
        dataPane.deleteTransformation(-1);
        expect(mockTransformer.setState).not.toHaveBeenCalled();

        dataPane.deleteTransformation(5);
        expect(mockTransformer.setState).not.toHaveBeenCalled();

        dataPane.deleteTransformation(3);
        expect(mockTransformer.setState).not.toHaveBeenCalled();
      });
    });

    describe('transformation tracking', () => {
      beforeEach(() => {
        jest.mocked(reportInteraction).mockClear();
      });

      it('reports grafana_panel_transformations_clicked with action add when addTransformation is called', () => {
        jest.spyOn(mockTransformer, 'reprocessTransformations').mockImplementation(() => {});

        dataPane.addTransformation('seriesToColumns');

        expect(reportInteraction).toHaveBeenCalledWith('grafana_panel_transformations_clicked', {
          context: 'query_editor_next',
          type: 'seriesToColumns',
          action: 'add',
        });
      });

      it('reports grafana_panel_transformations_clicked with action edit when updateTransformation is called', () => {
        const oldConfig = mockTransformations[1];
        const newConfig = { id: 'reduce', options: { mode: 'sum' } };

        dataPane.updateTransformation(oldConfig, newConfig);

        expect(reportInteraction).toHaveBeenCalledWith('grafana_panel_transformations_clicked', {
          context: 'query_editor_next',
          type: 'reduce',
          action: 'edit',
        });
      });

      it('reports grafana_panel_transformations_clicked with action delete when deleteTransformation is called', () => {
        dataPane.deleteTransformation(1);

        expect(reportInteraction).toHaveBeenCalledWith('grafana_panel_transformations_clicked', {
          context: 'query_editor_next',
          type: 'reduce',
          action: 'delete',
          total_transformations: 2,
        });
      });
    });

    describe('toggleTransformationDisabled', () => {
      it('should toggle the disabled state of a transformation', () => {
        dataPane.toggleTransformationDisabled(1);

        expect(mockTransformer.setState).toHaveBeenCalledWith({
          transformations: [
            { id: 'organize', options: {} },
            { id: 'reduce', options: {}, disabled: true },
            { id: 'filter', options: {} },
          ],
        });
      });

      it('should not toggle if the index is out of bounds', () => {
        dataPane.toggleTransformationDisabled(-1);
        expect(mockTransformer.setState).not.toHaveBeenCalled();

        dataPane.toggleTransformationDisabled(5);
        expect(mockTransformer.setState).not.toHaveBeenCalled();
      });
    });

    describe('transformations with a static refId', () => {
      const named: DataTransformerConfig = { id: 'reduce', refId: 'T-A', options: {} };
      const unnamed: DataTransformerConfig = { id: 'groupBy', options: {} };

      let namedTransformer: SceneDataTransformer;

      beforeEach(() => {
        namedTransformer = new SceneDataTransformer({
          transformations: [named, unnamed],
          $data: mockQueryRunner,
        });

        jest.spyOn(namedTransformer, 'setState');
        jest.spyOn(namedTransformer, 'reprocessTransformations').mockImplementation(() => {});
        mockPanel.state.$data = namedTransformer;
      });

      it('should keep the named transformation when another one is added', () => {
        dataPane.addTransformation('limit');

        expect(namedTransformer.setState).toHaveBeenCalledWith({
          transformations: [named, unnamed, { id: 'limit', options: {} }],
        });
      });

      it('should delete by an index that counts the named transformation', () => {
        dataPane.deleteTransformation(1);

        expect(namedTransformer.setState).toHaveBeenCalledWith({ transformations: [named] });
      });
    });
  });

  describe('addQuery', () => {
    const promDsSettings = {
      uid: 'prom-1',
      type: 'prometheus',
      name: 'Prometheus',
      meta: { mixed: false },
    } as unknown as DataSourceInstanceSettings;

    const mixedDsSettings = {
      uid: '-- Mixed --',
      type: 'mixed',
      name: 'Mixed',
      meta: { mixed: true },
    } as unknown as DataSourceInstanceSettings;

    const defaultDsSettings = {
      uid: 'gdev-testdata',
      type: 'testdata',
      name: 'TestData',
      meta: { mixed: false },
    } as unknown as DataSourceInstanceSettings;

    it('runs the first query added to an empty panel', () => {
      mockQueryRunnerState.queries = [];
      dataPane.setState({ dsSettings: defaultDsSettings });

      expect(dataPane.addQuery()).toBe('A');
      expect(mockQueryRunner.runQueries).toHaveBeenCalledTimes(1);
    });

    it('should assign the panel datasource when it is not Mixed', () => {
      mockQueryRunnerState.queries = [{ refId: 'A', datasource: { type: 'prometheus', uid: 'prom-1' } }];

      dataPane.setState({ dsSettings: promDsSettings });

      const refId = dataPane.addQuery();

      expect(refId).toBe('B');
      expect(mockQueryRunner.setState).toHaveBeenCalledWith({
        queries: expect.arrayContaining([
          expect.objectContaining({
            refId: 'B',
            datasource: getDataSourceRef(promDsSettings),
          }),
        ]),
      });
    });

    it('should assign the default datasource when the panel datasource is Mixed', async () => {
      mockQueryRunnerState.queries = [{ refId: 'A', datasource: { type: 'prometheus', uid: 'prom-1' } }];

      // Resolve the configured default through the real activation path (resolveDefaultDatasourceRef)
      // rather than stubbing defaultDatasourceRef into state, so a regression there fails this test.
      mockGetDataSourceInstance.mockResolvedValue({});
      mockGetInstanceSettings.mockImplementation((ref: unknown) =>
        ref === config.defaultDatasource ? defaultDsSettings : promDsSettings
      );

      dataPane.activate();
      // Let onActivate's async work (resolveDefaultDatasourceRef + loadDatasource) settle
      // before overriding dsSettings, so loadDatasource can't clobber the override.
      await new Promise((resolve) => setTimeout(resolve, 0));

      dataPane.setState({ dsSettings: mixedDsSettings });

      const refId = dataPane.addQuery();

      expect(refId).toBe('B');
      expect(mockQueryRunner.setState).toHaveBeenCalledWith({
        queries: expect.arrayContaining([
          expect.objectContaining({
            refId: 'B',
            datasource: getDataSourceRef(defaultDsSettings),
          }),
        ]),
      });
    });

    it('should leave the new query datasource undefined in Mixed mode when the default cannot be resolved', async () => {
      mockQueryRunnerState.queries = [{ refId: 'A', datasource: { type: 'prometheus', uid: 'prom-1' } }];

      // The configured default resolves to nothing, so resolveDefaultDatasourceRef leaves
      // defaultDatasourceRef unset. addQuery in Mixed mode must then leave the query's
      // datasource undefined (inherit the panel ds) rather than stamping a stale ref.
      mockGetDataSourceInstance.mockResolvedValue({});
      mockGetInstanceSettings.mockReturnValue(undefined);
      const consoleErrorSpy = jest.spyOn(console, 'error').mockImplementation();

      dataPane.activate();
      // Let onActivate's async work settle so defaultDatasourceRef reflects the (missing) default.
      await new Promise((resolve) => setTimeout(resolve, 0));

      dataPane.setState({ dsSettings: mixedDsSettings });

      const refId = dataPane.addQuery();

      expect(refId).toBe('B');
      const setStateCall = (mockQueryRunner.setState as jest.Mock).mock.calls.find(([args]) => args.queries);
      const newQuery = setStateCall![0].queries.find((q: DataQuery) => q.refId === refId);
      expect(newQuery?.datasource).toBeUndefined();

      consoleErrorSpy.mockRestore();
    });

    it('should preserve a caller-supplied datasource (e.g. expressions)', () => {
      mockQueryRunnerState.queries = [{ refId: 'A', datasource: { type: 'prometheus', uid: 'prom-1' } }];

      dataPane.setState({ dsSettings: promDsSettings });

      const expressionDs = { type: '__expr__', uid: '__expr__' };
      const refId = dataPane.addQuery({ datasource: expressionDs });

      expect(refId).toBe('B');
      expect(mockQueryRunner.setState).toHaveBeenCalledWith({
        queries: expect.arrayContaining([
          expect.objectContaining({
            refId: 'B',
            datasource: expressionDs,
          }),
        ]),
      });
    });

    it('switches the panel to Mixed when the added query brings another data source', () => {
      mockQueryRunnerState.datasource = { type: 'prometheus', uid: 'prom-1' };
      mockQueryRunnerState.queries = [{ refId: 'A', datasource: { type: 'prometheus', uid: 'prom-1' } }];
      dataPane.setState({ dsSettings: promDsSettings });
      const savedQuery = { refId: 'A', datasource: { type: 'prometheus', uid: 'prom-2' }, expr: 'up' };

      expect(dataPane.addQuery(savedQuery)).toBe('B');

      expect(mockQueryRunner.setState).toHaveBeenCalledTimes(1);
      expect(mockQueryRunner.setState).toHaveBeenCalledWith({
        queries: [
          { refId: 'A', datasource: { type: 'prometheus', uid: 'prom-1' } },
          { refId: 'B', hide: false, datasource: { type: 'prometheus', uid: 'prom-2' }, expr: 'up' },
        ],
        datasource: { type: 'mixed', uid: '-- Mixed --' },
      });
    });

    it('keeps a Mixed panel Mixed when the added query brings a third data source', () => {
      mockQueryRunnerState.datasource = { type: 'mixed', uid: '-- Mixed --' };
      mockQueryRunnerState.queries = [
        { refId: 'A', datasource: { type: 'prometheus', uid: 'prom-1' } },
        { refId: 'B', datasource: { type: 'prometheus', uid: 'prom-2' } },
      ];
      dataPane.setState({ dsSettings: mixedDsSettings });

      dataPane.addQuery({ datasource: { type: 'loki', uid: 'loki-1' } });

      expect(mockQueryRunner.setState).toHaveBeenCalledWith({
        queries: [
          { refId: 'A', datasource: { type: 'prometheus', uid: 'prom-1' } },
          { refId: 'B', datasource: { type: 'prometheus', uid: 'prom-2' } },
          { refId: 'C', hide: false, datasource: { type: 'loki', uid: 'loki-1' } },
        ],
      });
    });

    it('stamps the panel data source on queries without one when it switches to Mixed', () => {
      mockQueryRunnerState.datasource = { type: 'prometheus', uid: 'prom-1' };
      mockQueryRunnerState.queries = [{ refId: 'A' }];
      dataPane.setState({ dsSettings: promDsSettings });

      dataPane.addQuery({ datasource: { type: 'loki', uid: 'loki-1' } });

      expect(mockQueryRunner.setState).toHaveBeenCalledWith({
        queries: [
          { refId: 'A', datasource: { type: 'prometheus', uid: 'prom-1' } },
          { refId: 'B', hide: false, datasource: { type: 'loki', uid: 'loki-1' } },
        ],
        datasource: { type: 'mixed', uid: '-- Mixed --' },
      });
    });

    it.each([
      { name: 'an expression without a uid', ref: { type: '__expr__' } },
      { name: 'a legacy string expression', ref: '__expr__' },
      { name: 'a type-only data source', ref: { type: 'loki' } },
      { name: 'a legacy data source name', ref: 'Loki' },
    ])('keeps $name as it is when the panel switches to Mixed', ({ ref }) => {
      mockQueryRunnerState.datasource = { type: 'prometheus', uid: 'prom-1' };
      mockQueryRunnerState.queries = [
        { refId: 'A', datasource: { type: 'prometheus', uid: 'prom-1' } },
        { refId: 'B', datasource: ref },
      ];
      dataPane.setState({ dsSettings: promDsSettings });

      dataPane.addQuery({ datasource: { type: 'prometheus', uid: 'prom-2' } });

      expect(mockQueryRunner.setState).toHaveBeenCalledWith({
        queries: [
          { refId: 'A', datasource: { type: 'prometheus', uid: 'prom-1' } },
          { refId: 'B', datasource: ref },
          { refId: 'C', hide: false, datasource: { type: 'prometheus', uid: 'prom-2' } },
        ],
        datasource: { type: 'mixed', uid: '-- Mixed --' },
      });
    });

    it('does not switch the panel to Mixed over a query that names its data source without a uid', () => {
      mockQueryRunnerState.datasource = { type: 'prometheus', uid: 'prom-1' };
      mockQueryRunnerState.queries = [
        { refId: 'A', datasource: { type: 'prometheus', uid: 'prom-1' } },
        { refId: 'B', datasource: { type: 'loki' } },
      ];
      dataPane.setState({ dsSettings: promDsSettings });

      dataPane.addQuery({ datasource: { type: 'prometheus', uid: 'prom-1' } });

      expect(mockQueryRunner.setState).toHaveBeenCalledWith({
        queries: [
          { refId: 'A', datasource: { type: 'prometheus', uid: 'prom-1' } },
          { refId: 'B', datasource: { type: 'loki' } },
          { refId: 'C', hide: false, datasource: { type: 'prometheus', uid: 'prom-1' } },
        ],
      });
    });

    it('stamps the default data source on queries without one when a panel without a data source switches to Mixed', () => {
      mockQueryRunnerState.queries = [{ refId: 'A' }];
      dataPane.setState({
        dsSettings: promDsSettings,
        defaultDatasourceRef: { type: 'testdata', uid: 'gdev-testdata' },
      });

      dataPane.addQuery({ datasource: { type: 'loki', uid: 'loki-1' } });

      expect(mockQueryRunner.setState).toHaveBeenCalledWith({
        queries: [
          { refId: 'A', datasource: { type: 'testdata', uid: 'gdev-testdata' } },
          { refId: 'B', hide: false, datasource: { type: 'loki', uid: 'loki-1' } },
        ],
        datasource: { type: 'mixed', uid: '-- Mixed --' },
      });
    });

    it('stamps the first query data source on queries without one when a panel without a data source switches to Mixed', () => {
      mockQueryRunnerState.queries = [
        { refId: 'A', datasource: { type: 'prometheus', uid: 'prom-1' } },
        { refId: 'B' },
      ];
      dataPane.setState({
        dsSettings: promDsSettings,
        defaultDatasourceRef: { type: 'testdata', uid: 'gdev-testdata' },
      });

      dataPane.addQuery({ datasource: { type: 'loki', uid: 'loki-1' } });

      expect(mockQueryRunner.setState).toHaveBeenCalledWith({
        queries: [
          { refId: 'A', datasource: { type: 'prometheus', uid: 'prom-1' } },
          { refId: 'B', datasource: { type: 'prometheus', uid: 'prom-1' } },
          { refId: 'C', hide: false, datasource: { type: 'loki', uid: 'loki-1' } },
        ],
        datasource: { type: 'mixed', uid: '-- Mixed --' },
      });
    });

    it.each([
      {
        name: 'an expression comes first',
        queries: [
          { refId: 'A', datasource: { type: '__expr__', uid: '__expr__' }, type: 'math', expression: '$B' },
          { refId: 'B', datasource: { type: 'prometheus', uid: 'prom-1' } },
          { refId: 'C' },
        ],
        stamped: [
          { refId: 'A', datasource: { type: '__expr__', uid: '__expr__' }, type: 'math', expression: '$B' },
          { refId: 'B', datasource: { type: 'prometheus', uid: 'prom-1' } },
          { refId: 'C', datasource: { type: 'prometheus', uid: 'prom-1' } },
        ],
        addedRefId: 'D',
      },
      {
        name: 'the first query has a null data source',
        queries: [
          { refId: 'A', datasource: null },
          { refId: 'B', datasource: { type: 'prometheus', uid: 'prom-1' } },
        ],
        stamped: [
          { refId: 'A', datasource: { type: 'prometheus', uid: 'prom-1' } },
          { refId: 'B', datasource: { type: 'prometheus', uid: 'prom-1' } },
        ],
        addedRefId: 'C',
      },
    ])('stamps the data source the runner falls back to when $name', ({ queries, stamped, addedRefId }) => {
      mockQueryRunnerState.queries = queries;
      dataPane.setState({
        dsSettings: promDsSettings,
        defaultDatasourceRef: { type: 'testdata', uid: 'gdev-testdata' },
      });

      dataPane.addQuery({ datasource: { type: 'loki', uid: 'loki-1' } });

      expect(mockQueryRunner.setState).toHaveBeenCalledWith({
        queries: [...stamped, { refId: addedRefId, hide: false, datasource: { type: 'loki', uid: 'loki-1' } }],
        datasource: { type: 'mixed', uid: '-- Mixed --' },
      });
    });

    it('keeps a panel without a data source as is when the added query uses the data source of its first query', () => {
      mockQueryRunnerState.queries = [{ refId: 'A', datasource: { type: 'prometheus', uid: 'prom-1' } }];
      dataPane.setState({ dsSettings: promDsSettings });

      dataPane.addQuery({ datasource: { type: 'prometheus', uid: 'prom-1' } });

      expect(mockQueryRunner.setState).toHaveBeenCalledWith({
        queries: [
          { refId: 'A', datasource: { type: 'prometheus', uid: 'prom-1' } },
          { refId: 'B', hide: false, datasource: { type: 'prometheus', uid: 'prom-1' } },
        ],
      });
    });

    it('does not merge the panel data source defaults into a query for another data source', () => {
      mockQueryRunnerState.datasource = { type: 'prometheus', uid: 'prom-1' };
      mockQueryRunnerState.queries = [{ refId: 'A', datasource: { type: 'prometheus', uid: 'prom-1' } }];
      dataPane.setState({
        dsSettings: promDsSettings,
        datasource: {
          uid: 'prom-1',
          getDefaultQuery: () => ({ expr: '', range: true, instant: false }),
        } as unknown as DataSourceApi,
      });
      const savedQuery = {
        refId: 'A',
        datasource: { type: 'loki', uid: 'loki-1' },
        expr: '{job="api"}',
        queryType: 'range',
      };

      dataPane.addQuery(savedQuery);

      const [{ queries }] = jest.mocked(mockQueryRunner.setState).mock.calls[0];
      expect(queries?.[1]).toEqual({
        refId: 'B',
        hide: false,
        datasource: { type: 'loki', uid: 'loki-1' },
        expr: '{job="api"}',
        queryType: 'range',
      });
    });

    it('merges the panel data source defaults into a new blank query', () => {
      mockQueryRunnerState.datasource = { type: 'prometheus', uid: 'prom-1' };
      mockQueryRunnerState.queries = [{ refId: 'A', datasource: { type: 'prometheus', uid: 'prom-1' } }];
      dataPane.setState({
        dsSettings: promDsSettings,
        datasource: { getDefaultQuery: () => ({ expr: '', range: true, instant: false }) } as unknown as DataSourceApi,
      });

      dataPane.addQuery();

      const [{ queries }] = jest.mocked(mockQueryRunner.setState).mock.calls[0];
      expect(queries?.[1]).toEqual({
        refId: 'B',
        hide: false,
        datasource: { type: 'prometheus', uid: 'prom-1' },
        expr: '',
        range: true,
        instant: false,
      });
    });

    it('merges the panel data source defaults under a query for the panel data source', () => {
      mockQueryRunnerState.datasource = { type: 'prometheus', uid: 'prom-1' };
      mockQueryRunnerState.queries = [{ refId: 'A', datasource: { type: 'prometheus', uid: 'prom-1' } }];
      dataPane.setState({
        dsSettings: promDsSettings,
        datasource: {
          uid: 'prom-1',
          getDefaultQuery: () => ({ expr: '', range: true, instant: false }),
        } as unknown as DataSourceApi,
      });
      const savedQuery = { refId: 'A', datasource: { type: 'prometheus', uid: 'prom-1' }, expr: 'up' };

      dataPane.addQuery(savedQuery);

      const [{ queries }] = jest.mocked(mockQueryRunner.setState).mock.calls[0];
      expect(queries?.[1]).toEqual({
        refId: 'B',
        hide: false,
        datasource: { type: 'prometheus', uid: 'prom-1' },
        expr: 'up',
        range: true,
        instant: false,
      });
    });

    it('adds an expression without the panel data source defaults and keeps the panel data source', () => {
      mockQueryRunnerState.datasource = { type: 'prometheus', uid: 'prom-1' };
      mockQueryRunnerState.queries = [{ refId: 'A', datasource: { type: 'prometheus', uid: 'prom-1' } }];
      dataPane.setState({
        dsSettings: promDsSettings,
        datasource: {
          uid: 'prom-1',
          getDefaultQuery: () => ({ expr: '', range: true, instant: false }),
        } as unknown as DataSourceApi,
      });
      const expression = { datasource: { type: '__expr__', uid: '__expr__' }, type: 'math', expression: '$A * 2' };

      dataPane.addQuery(expression);

      expect(mockQueryRunner.setState).toHaveBeenCalledWith({
        queries: [
          { refId: 'A', datasource: { type: 'prometheus', uid: 'prom-1' } },
          {
            refId: 'B',
            hide: false,
            datasource: { type: '__expr__', uid: '__expr__' },
            type: 'math',
            expression: '$A * 2',
          },
        ],
      });
    });
  });

  describe('updateSelectedQuery', () => {
    it('keeps a Mixed panel Mixed while a query is edited without changing its data source', () => {
      mockQueryRunnerState.datasource = { type: 'mixed', uid: '-- Mixed --' };
      mockQueryRunnerState.queries = [
        { refId: 'A', datasource: { type: 'prometheus', uid: 'prom-1' } },
        { refId: 'B', datasource: { type: 'prometheus', uid: 'prom-1' } },
      ];
      const edited = { refId: 'B', datasource: { type: 'prometheus', uid: 'prom-1' }, expr: 'up' };

      dataPane.updateSelectedQuery(edited, 'B');

      expect(mockQueryRunner.setState).toHaveBeenCalledTimes(1);
      expect(mockQueryRunner.setState).toHaveBeenCalledWith({
        queries: [{ refId: 'A', datasource: { type: 'prometheus', uid: 'prom-1' } }, edited],
      });
    });

    it('leaves the panel data source alone while a query that names another data source is edited', () => {
      mockQueryRunnerState.datasource = { type: 'prometheus', uid: 'prom-1' };
      mockQueryRunnerState.queries = [{ refId: 'A', datasource: { type: 'prometheus', uid: 'prom-2' } }];
      const edited = { refId: 'A', datasource: { type: 'prometheus', uid: 'prom-2' }, expr: 'up' };

      dataPane.updateSelectedQuery(edited, 'A');

      expect(mockQueryRunner.setState).toHaveBeenCalledTimes(1);
      expect(mockQueryRunner.setState).toHaveBeenCalledWith({ queries: [edited] });
    });

    it('switches the panel to the data source of its only query when that query is replaced', () => {
      mockQueryRunnerState.datasource = { type: 'prometheus', uid: 'prom-1' };
      mockQueryRunnerState.queries = [{ refId: 'A', datasource: { type: 'prometheus', uid: 'prom-1' } }];
      const replacement = { refId: 'A', datasource: { type: 'prometheus', uid: 'prom-2' }, expr: 'up' };

      dataPane.updateSelectedQuery(replacement, 'A');

      expect(mockQueryRunner.setState).toHaveBeenCalledTimes(1);
      expect(mockQueryRunner.setState).toHaveBeenCalledWith({
        queries: [replacement],
        datasource: { type: 'prometheus', uid: 'prom-2' },
      });
    });

    it('gives a panel without a data source the data source of its only query when that query is replaced', () => {
      mockQueryRunnerState.queries = [{ refId: 'A', datasource: { type: 'prometheus', uid: 'prom-1' } }];
      const replacement = { refId: 'A', datasource: { type: 'prometheus', uid: 'prom-2' }, expr: 'up' };

      dataPane.updateSelectedQuery(replacement, 'A');

      expect(mockQueryRunner.setState).toHaveBeenCalledWith({
        queries: [replacement],
        datasource: { type: 'prometheus', uid: 'prom-2' },
      });
    });

    it('switches the panel to Mixed when one of its queries is replaced with another data source', () => {
      mockQueryRunnerState.datasource = { type: 'prometheus', uid: 'prom-1' };
      mockQueryRunnerState.queries = [
        { refId: 'A', datasource: { type: 'prometheus', uid: 'prom-1' } },
        { refId: 'B', datasource: { type: 'prometheus', uid: 'prom-1' } },
      ];
      const replacement = { refId: 'B', datasource: { type: 'prometheus', uid: 'prom-2' }, expr: 'up' };

      dataPane.updateSelectedQuery(replacement, 'B');

      expect(mockQueryRunner.setState).toHaveBeenCalledWith({
        queries: [{ refId: 'A', datasource: { type: 'prometheus', uid: 'prom-1' } }, replacement],
        datasource: { type: 'mixed', uid: '-- Mixed --' },
      });
    });

    it('moves a Mixed panel back to one data source when the replacement leaves only one in use', () => {
      mockQueryRunnerState.datasource = { type: 'mixed', uid: '-- Mixed --' };
      mockQueryRunnerState.queries = [
        { refId: 'A', datasource: { type: 'prometheus', uid: 'prom-1' } },
        { refId: 'B', datasource: { type: 'loki', uid: 'loki-1' } },
      ];
      const replacement = { refId: 'B', datasource: { type: 'prometheus', uid: 'prom-1' }, expr: 'up' };

      dataPane.updateSelectedQuery(replacement, 'B');

      expect(mockQueryRunner.setState).toHaveBeenCalledWith({
        queries: [{ refId: 'A', datasource: { type: 'prometheus', uid: 'prom-1' } }, replacement],
        datasource: { type: 'prometheus', uid: 'prom-1' },
      });
    });
  });

  describe('data source variables', () => {
    const variableRef = { type: 'prometheus', uid: '${ds}' };
    const savedQuery = { refId: 'A', datasource: { type: 'prometheus', uid: 'prom-1' }, expr: 'up' };
    const promInstance = { uid: 'prom-1', name: 'Prometheus' } as unknown as DataSourceApi;
    const otherPromInstance = { uid: 'prom-2', name: 'Other Prometheus' } as unknown as DataSourceApi;
    const expressionInstance = { uid: '__expr__', name: 'Expression' } as unknown as DataSourceApi;

    beforeEach(() => {
      mockVariables.scope = mockPanel;
      mockVariables.values = { ds: 'prom-1' };
    });

    afterEach(() => {
      mockVariables.scope = undefined;
      mockVariables.values = {};
    });

    it.each([
      { name: 'points at its data source', uid: '${ds}', key: 'ds', value: 'prom-1', loaded: promInstance },
      { name: 'is written as $ds', uid: '$ds', key: 'ds', value: 'prom-1', loaded: promInstance },
      { name: 'has several values', uid: '${ds}', key: 'ds', value: ['prom-1', 'prom-2'], loaded: promInstance },
      { name: 'holds the data source name', uid: '${ds}', key: 'ds', value: 'Prometheus', loaded: promInstance },
      { name: 'is used as ${ds:text}', uid: '${ds:text}', key: 'ds:text', value: 'Prometheus', loaded: promInstance },
      { name: 'points at another data source', uid: '${ds}', key: 'ds', value: 'prom-2', loaded: otherPromInstance },
    ])(
      'makes a panel on a variable Mixed when the added query names a data source and the variable $name',
      ({ uid, key, value, loaded }) => {
        const panelRef = { type: 'prometheus', uid };
        mockVariables.values = { [key]: value };
        mockQueryRunnerState.datasource = panelRef;
        mockQueryRunnerState.queries = [{ refId: 'A', datasource: panelRef }];
        dataPane.setState({ datasource: loaded });

        dataPane.addQuery(savedQuery);

        expect(mockQueryRunner.setState).toHaveBeenCalledWith({
          queries: [
            { refId: 'A', datasource: panelRef },
            { refId: 'B', hide: false, datasource: { type: 'prometheus', uid: 'prom-1' }, expr: 'up' },
          ],
          datasource: { type: 'mixed', uid: '-- Mixed --' },
        });
      }
    );

    it('keeps a panel on its variable and merges the panel data source defaults when the added query names the same variable', () => {
      mockQueryRunnerState.datasource = variableRef;
      mockQueryRunnerState.queries = [{ refId: 'A', datasource: variableRef }];
      dataPane.setState({
        datasource: {
          uid: 'prom-1',
          getDefaultQuery: () => ({ expr: '', range: true, instant: false }),
        } as unknown as DataSourceApi,
      });
      const pluginQuery = { refId: 'A', datasource: variableRef, expr: 'up' };

      dataPane.addQuery(pluginQuery);

      expect(mockQueryRunner.setState).toHaveBeenCalledWith({
        queries: [
          { refId: 'A', datasource: variableRef },
          { refId: 'B', hide: false, datasource: variableRef, expr: 'up', range: true, instant: false },
        ],
      });
    });

    it('makes a panel without a data source Mixed and stamps the variable its queries use when the added query names the data source it points at', () => {
      mockQueryRunnerState.queries = [{ refId: 'A', datasource: variableRef }, { refId: 'B' }];
      dataPane.setState({ defaultDatasourceRef: { type: 'testdata', uid: 'gdev-testdata' } });

      dataPane.addQuery(savedQuery);

      expect(mockQueryRunner.setState).toHaveBeenCalledWith({
        queries: [
          { refId: 'A', datasource: variableRef },
          { refId: 'B', datasource: variableRef },
          { refId: 'C', hide: false, datasource: { type: 'prometheus', uid: 'prom-1' }, expr: 'up' },
        ],
        datasource: { type: 'mixed', uid: '-- Mixed --' },
      });
    });

    it.each([
      { name: 'the expression its first query uses', loaded: expressionInstance },
      { name: 'the data source the variable points at', loaded: promInstance },
      { name: 'another data source', loaded: otherPromInstance },
    ])('gives the same result whatever data source the editor has loaded, here $name', ({ loaded }) => {
      mockVariables.values = { ds: 'Prometheus' };
      const expressionRef = { type: '__expr__', uid: '__expr__' };
      mockQueryRunnerState.queries = [
        { refId: 'A', datasource: expressionRef, type: 'math', expression: '$B * 2' },
        { refId: 'B', datasource: variableRef },
        { refId: 'C' },
      ];
      dataPane.setState({ datasource: loaded });
      const variableQuery = { refId: 'A', datasource: variableRef, expr: 'up' };

      dataPane.addQuery(variableQuery);
      dataPane.addQuery(savedQuery);

      const [[onVariable], [onDatasource]] = jest.mocked(mockQueryRunner.setState).mock.calls;
      expect(onVariable).not.toHaveProperty('datasource');
      expect(onDatasource.datasource).toEqual({ type: 'mixed', uid: '-- Mixed --' });
      expect(onDatasource.queries?.map((query) => query.datasource)).toEqual([
        expressionRef,
        variableRef,
        variableRef,
        { type: 'prometheus', uid: 'prom-1' },
      ]);
    });

    it('moves a panel off its variable when its only query is replaced with one on the data source the variable points at', () => {
      mockQueryRunnerState.datasource = variableRef;
      mockQueryRunnerState.queries = [{ refId: 'A', datasource: variableRef }];

      dataPane.updateSelectedQuery(savedQuery, 'A');

      expect(mockQueryRunner.setState).toHaveBeenCalledWith({
        queries: [savedQuery],
        datasource: { type: 'prometheus', uid: 'prom-1' },
      });
    });

    it('moves a panel off its variable when a query is replaced with several saved queries on the data source it points at', () => {
      mockQueryRunnerState.datasource = variableRef;
      mockQueryRunnerState.queries = [{ refId: 'A', datasource: variableRef }];

      dataPane.replaceQuery('A', [
        { refId: 'X', datasource: { type: 'prometheus', uid: 'prom-1' }, expr: 'up' } as DataQuery,
        { refId: 'Y', datasource: { type: 'prometheus', uid: 'prom-1' }, expr: 'rate(x[5m])' } as DataQuery,
      ]);

      expect(mockQueryRunner.setState).toHaveBeenCalledWith({
        queries: [
          { refId: 'A', datasource: { type: 'prometheus', uid: 'prom-1' }, expr: 'up' },
          { refId: 'B', hide: false, datasource: { type: 'prometheus', uid: 'prom-1' }, expr: 'rate(x[5m])' },
        ],
        datasource: { type: 'prometheus', uid: 'prom-1' },
      });
    });

    it('stamps the variable on queries without a data source when a query on another data source makes the panel Mixed', () => {
      mockQueryRunnerState.datasource = variableRef;
      mockQueryRunnerState.queries = [{ refId: 'A' }];

      dataPane.addQuery({ datasource: { type: 'prometheus', uid: 'prom-2' } });

      expect(mockQueryRunner.setState).toHaveBeenCalledWith({
        queries: [
          { refId: 'A', datasource: variableRef },
          { refId: 'B', hide: false, datasource: { type: 'prometheus', uid: 'prom-2' } },
        ],
        datasource: { type: 'mixed', uid: '-- Mixed --' },
      });
    });

    it('moves a panel to the variable a replacement names even when it points at the panel data source', () => {
      mockQueryRunnerState.datasource = { type: 'prometheus', uid: 'prom-1' };
      mockQueryRunnerState.queries = [{ refId: 'A', datasource: { type: 'prometheus', uid: 'prom-1' } }];
      const replacement = { refId: 'A', datasource: variableRef, expr: 'up' };

      dataPane.updateSelectedQuery(replacement, 'A');

      expect(mockQueryRunner.setState).toHaveBeenCalledWith({ queries: [replacement], datasource: variableRef });
    });

    it.each([
      { name: 'the panel data source', value: 'prom-1', defaults: { range: true, instant: false } },
      { name: 'another data source', value: 'prom-2', defaults: {} },
      { name: 'the panel data source first', value: ['prom-1', 'prom-2'], defaults: { range: true, instant: false } },
      { name: 'another data source first', value: ['prom-2', 'prom-1'], defaults: {} },
    ])(
      'merges the panel data source defaults only when the variable a query names points at $name',
      ({ value, defaults }) => {
        mockVariables.values.ds = value;
        mockQueryRunnerState.datasource = { type: 'prometheus', uid: 'prom-1' };
        mockQueryRunnerState.queries = [{ refId: 'A', datasource: { type: 'prometheus', uid: 'prom-1' } }];
        dataPane.setState({
          datasource: {
            uid: 'prom-1',
            getDefaultQuery: () => ({ expr: '', range: true, instant: false }),
          } as unknown as DataSourceApi,
        });

        const pluginQuery = { refId: 'A', datasource: variableRef, expr: 'up' };

        dataPane.addQuery(pluginQuery);

        const [{ queries }] = jest.mocked(mockQueryRunner.setState).mock.calls[0];
        expect(queries?.[1]).toEqual({ refId: 'B', hide: false, datasource: variableRef, expr: 'up', ...defaults });
      }
    );

    it('merges the panel data source defaults when the variable a query names holds its name', () => {
      mockVariables.values = { ds: 'Prometheus' };
      mockQueryRunnerState.datasource = { type: 'prometheus', uid: 'prom-1' };
      mockQueryRunnerState.queries = [{ refId: 'A', datasource: { type: 'prometheus', uid: 'prom-1' } }];
      dataPane.setState({
        datasource: {
          uid: 'prom-1',
          name: 'Prometheus',
          getDefaultQuery: () => ({ expr: '', range: true, instant: false }),
        } as unknown as DataSourceApi,
      });
      const pluginQuery = { refId: 'A', datasource: variableRef, expr: 'up' };

      dataPane.addQuery(pluginQuery);

      const [{ queries }] = jest.mocked(mockQueryRunner.setState).mock.calls[0];
      expect(queries?.[1]).toEqual({
        refId: 'B',
        hide: false,
        datasource: variableRef,
        expr: 'up',
        range: true,
        instant: false,
      });
    });
  });

  describe('replacing a query with saved queries', () => {
    const promDsSettings = {
      uid: 'prom-1',
      type: 'prometheus',
      name: 'Prometheus',
      meta: { mixed: false },
    } as unknown as DataSourceInstanceSettings;

    beforeEach(() => {
      jest.mocked(mockQueryRunner.setState).mockImplementation((update) => {
        Object.assign(mockQueryRunnerState, update);
      });
    });

    afterEach(() => {
      jest.mocked(mockQueryRunner.setState).mockReset();
    });

    it('ends up Mixed in one update with each saved query on its own data source', () => {
      mockQueryRunnerState.datasource = { type: 'prometheus', uid: 'prom-1' };
      mockQueryRunnerState.queries = [{ refId: 'A', datasource: { type: 'prometheus', uid: 'prom-1' } }];
      dataPane.setState({
        dsSettings: promDsSettings,
        datasource: {
          uid: 'prom-1',
          getDefaultQuery: () => ({ expr: '', range: true, instant: false }),
        } as unknown as DataSourceApi,
      });
      const remoteQuery = { refId: 'A', datasource: { type: 'prometheus', uid: 'prom-2' }, expr: 'up' };
      const localQuery = { refId: 'A', datasource: { type: 'prometheus', uid: 'prom-1' }, expr: 'node_load1' };

      dataPane.replaceQuery('A', [remoteQuery, localQuery]);

      expect(mockQueryRunner.setState).toHaveBeenCalledTimes(1);
      expect(mockQueryRunnerState.datasource).toEqual({ type: 'mixed', uid: '-- Mixed --' });
      expect(mockQueryRunnerState.queries).toEqual([
        { refId: 'A', datasource: { type: 'prometheus', uid: 'prom-2' }, expr: 'up' },
        {
          refId: 'B',
          hide: false,
          datasource: { type: 'prometheus', uid: 'prom-1' },
          expr: 'node_load1',
          range: true,
          instant: false,
        },
      ]);
    });

    it('puts the saved queries where the replaced one was and gives the rest new refIds', () => {
      const prom1 = { type: 'prometheus', uid: 'prom-1' };
      mockQueryRunnerState.datasource = prom1;
      mockQueryRunnerState.queries = [
        { refId: 'A', datasource: prom1, expr: 'a' },
        { refId: 'B', datasource: prom1, expr: 'b' },
        { refId: 'C', datasource: prom1, expr: 'c' },
      ];
      dataPane.setState({ dsSettings: promDsSettings });
      const x = { refId: 'X', datasource: prom1, expr: 'x', hide: true };
      const y = { refId: 'Y', datasource: prom1, expr: 'y', hide: true };
      const z = { refId: 'A', datasource: prom1, expr: 'z' };

      dataPane.replaceQuery('B', [x, y, z]);

      expect(mockQueryRunner.setState).toHaveBeenCalledTimes(1);
      expect(mockQueryRunner.setState).toHaveBeenCalledWith({
        queries: [
          { refId: 'A', datasource: prom1, expr: 'a' },
          { refId: 'B', datasource: prom1, expr: 'x', hide: true },
          { refId: 'D', datasource: prom1, expr: 'y', hide: false },
          { refId: 'E', datasource: prom1, expr: 'z', hide: false },
          { refId: 'C', datasource: prom1, expr: 'c' },
        ],
      });
    });

    it('gives a saved query without a data source the panel data source it had before the replace', () => {
      mockQueryRunnerState.datasource = { type: 'prometheus', uid: 'prom-1' };
      mockQueryRunnerState.queries = [{ refId: 'A', datasource: { type: 'prometheus', uid: 'prom-1' } }];
      dataPane.setState({
        dsSettings: promDsSettings,
        datasource: { getDefaultQuery: () => ({ expr: '', range: true, instant: false }) } as unknown as DataSourceApi,
      });

      const remoteQuery = { refId: 'A', datasource: { type: 'prometheus', uid: 'prom-2' }, expr: 'up' };
      const queryWithoutDatasource = { refId: 'B', expr: 'node_load1' };

      dataPane.replaceQuery('A', [remoteQuery, queryWithoutDatasource]);

      expect(mockQueryRunner.setState).toHaveBeenCalledTimes(1);
      expect(mockQueryRunnerState.datasource).toEqual({ type: 'mixed', uid: '-- Mixed --' });
      expect(mockQueryRunnerState.queries).toEqual([
        { refId: 'A', datasource: { type: 'prometheus', uid: 'prom-2' }, expr: 'up' },
        {
          refId: 'B',
          hide: false,
          datasource: { type: 'prometheus', uid: 'prom-1' },
          expr: 'node_load1',
          range: true,
          instant: false,
        },
      ]);
    });

    it('stamps the data source the other queries were running on when a panel without one goes Mixed', () => {
      mockQueryRunnerState.queries = [
        { refId: 'A', datasource: { type: 'prometheus', uid: 'prom-1' } },
        { refId: 'B' },
      ];
      const remoteQuery = { refId: 'A', datasource: { type: 'prometheus', uid: 'prom-2' }, expr: 'up' };
      const logsQuery = { refId: 'B', datasource: { type: 'loki', uid: 'loki-1' }, expr: '{job="api"}' };

      dataPane.replaceQuery('A', [remoteQuery, logsQuery]);

      expect(mockQueryRunner.setState).toHaveBeenCalledTimes(1);
      expect(mockQueryRunnerState.datasource).toEqual({ type: 'mixed', uid: '-- Mixed --' });
      expect(mockQueryRunnerState.queries).toEqual([
        { refId: 'A', datasource: { type: 'prometheus', uid: 'prom-2' }, expr: 'up' },
        { refId: 'C', hide: false, datasource: { type: 'loki', uid: 'loki-1' }, expr: '{job="api"}' },
        { refId: 'B', datasource: { type: 'prometheus', uid: 'prom-1' } },
      ]);
    });

    it('moves a Mixed panel to the one data source the saved queries leave in use', () => {
      const prom1 = { type: 'prometheus', uid: 'prom-1' };
      mockQueryRunnerState.datasource = { type: 'mixed', uid: '-- Mixed --' };
      mockQueryRunnerState.queries = [
        { refId: 'A', datasource: { type: 'loki', uid: 'loki-1' } },
        { refId: 'B', datasource: prom1 },
      ];

      const first = { refId: 'A', datasource: prom1, expr: 'up' };
      const second = { refId: 'B', datasource: prom1, expr: 'node_load1' };

      dataPane.replaceQuery('A', [first, second]);

      expect(mockQueryRunner.setState).toHaveBeenCalledTimes(1);
      expect(mockQueryRunnerState.datasource).toEqual(prom1);
      expect(mockQueryRunnerState.queries).toEqual([
        { refId: 'A', datasource: prom1, expr: 'up' },
        { refId: 'C', hide: false, datasource: prom1, expr: 'node_load1' },
        { refId: 'B', datasource: prom1 },
      ]);
    });

    it.each([
      { panel: 'that data source', others: [], expected: { type: 'prometheus', uid: 'prom-2' } },
      {
        panel: 'Mixed',
        others: [{ refId: 'B', datasource: { type: 'prometheus', uid: 'prom-1' } }],
        expected: { type: 'mixed', uid: '-- Mixed --' },
      },
    ])(
      'switches the panel to $panel when the replaced query already named the data source of the saved one',
      ({ others, expected }) => {
        const prom2 = { type: 'prometheus', uid: 'prom-2' };
        mockQueryRunnerState.datasource = { type: 'prometheus', uid: 'prom-1' };
        mockQueryRunnerState.queries = [{ refId: 'A', datasource: prom2 }, ...others];
        const savedQuery = { refId: 'X', datasource: prom2, expr: 'up' };

        dataPane.replaceQuery('A', [savedQuery]);

        expect(mockQueryRunner.setState).toHaveBeenCalledTimes(1);
        expect(mockQueryRunner.setState).toHaveBeenCalledWith({
          queries: [{ ...savedQuery, refId: 'A' }, ...others],
          datasource: expected,
        });
      }
    );

    it.each([
      { name: 'the query is no longer there', refId: 'Z', replacements: [{ refId: 'X' }] },
      { name: 'there is nothing to replace it with', refId: 'A', replacements: [] },
    ])('does nothing when $name', ({ refId, replacements }) => {
      mockQueryRunnerState.datasource = { type: 'prometheus', uid: 'prom-1' };
      mockQueryRunnerState.queries = [{ refId: 'A', datasource: { type: 'prometheus', uid: 'prom-1' } }];

      dataPane.replaceQuery(refId, replacements);

      expect(mockQueryRunner.setState).not.toHaveBeenCalled();
    });
  });

  describe('multiple Dashboard data source queries', () => {
    const mixed = { type: 'mixed', uid: '-- Mixed --' };
    const dashboard = { type: 'datasource', uid: '-- Dashboard --' };
    const prom1 = { type: 'prometheus', uid: 'prom-1' };
    const expression = { type: '__expr__', uid: '__expr__' };
    const cpuPanelQuery = { refId: 'A', datasource: dashboard, panelId: 1 };
    const memoryPanelQuery = { refId: 'B', datasource: dashboard, panelId: 2 };

    beforeEach(() => {
      mockGetDataSourceInstance.mockReset().mockResolvedValue({});
      mockGetInstanceSettings.mockReset().mockImplementation((ref: DataSourceRef) => ref);
      jest.mocked(mockQueryRunner.setState).mockImplementation((update) => {
        Object.assign(mockQueryRunnerState, update);
      });
      dataPane.setState({ dsSettings: { ...dashboard, meta: {} } as DataSourceInstanceSettings });
    });

    afterEach(() => {
      mockGetDataSourceInstance.mockReset();
      mockGetInstanceSettings.mockReset();
      jest.mocked(mockQueryRunner.setState).mockReset();
    });

    it('keeps a Mixed panel Mixed when a query is replaced with a second Dashboard query', () => {
      mockQueryRunnerState.datasource = mixed;
      mockQueryRunnerState.queries = [{ refId: 'A', datasource: prom1 }, memoryPanelQuery];

      dataPane.updateSelectedQuery(cpuPanelQuery, 'A');

      expect(mockQueryRunnerState.datasource).toEqual(mixed);
      expect(mockQueryRunnerState.queries).toEqual([cpuPanelQuery, memoryPanelQuery]);
    });

    it.each([
      { name: 'the other query is deleted', change: () => dataPane.deleteQuery('C') },
      { name: 'the other query is deleted in bulk', change: () => dataPane.bulkDeleteQueries(['C']) },
      { name: 'the other query moves to it', change: () => dataPane.changeDataSource(dashboard, 'C') },
      { name: 'every query moves to it', change: () => dataPane.bulkChangeDataSource(['A', 'B', 'C'], dashboard) },
      { name: 'they are reordered', change: () => dataPane.updateQueries([memoryPanelQuery, cpuPanelQuery]) },
    ])('keeps a Mixed panel with two Dashboard queries Mixed when $name', async ({ change }) => {
      mockQueryRunnerState.datasource = mixed;
      mockQueryRunnerState.queries = [cpuPanelQuery, memoryPanelQuery, { refId: 'C', datasource: prom1 }];

      await change();

      expect(mockQueryRunnerState.datasource).toEqual(mixed);
    });

    it('moves a Mixed panel to the Dashboard data source when only one Dashboard query is left', () => {
      mockQueryRunnerState.datasource = mixed;
      mockQueryRunnerState.queries = [cpuPanelQuery, memoryPanelQuery];

      dataPane.deleteQuery('B');

      expect(mockQueryRunnerState.datasource).toEqual(dashboard);
    });

    it.each([
      {
        name: 'a saved query is added',
        change: () => dataPane.addQuery(memoryPanelQuery),
        added: { ...memoryPanelQuery, hide: false },
      },
      {
        name: 'a blank query is added',
        change: () => dataPane.addQuery(),
        added: { refId: 'B', hide: false, datasource: dashboard },
      },
      {
        name: 'its query is duplicated',
        change: () => dataPane.duplicateQuery('A'),
        added: { ...cpuPanelQuery, refId: 'B' },
      },
    ])('switches a Dashboard panel to Mixed in one update when $name', ({ change, added }) => {
      mockQueryRunnerState.datasource = dashboard;
      mockQueryRunnerState.queries = [cpuPanelQuery];

      change();

      expect(mockQueryRunner.setState).toHaveBeenCalledTimes(1);
      expect(mockQueryRunner.setState).toHaveBeenCalledWith({ queries: [cpuPanelQuery, added], datasource: mixed });
    });

    it('counts a query that inherits the Dashboard data source and stamps it when the panel goes Mixed', () => {
      mockQueryRunnerState.datasource = dashboard;
      mockQueryRunnerState.queries = [{ refId: 'A', panelId: 1 }];

      dataPane.addQuery(memoryPanelQuery);

      expect(mockQueryRunner.setState).toHaveBeenCalledWith({
        queries: [cpuPanelQuery, { ...memoryPanelQuery, hide: false }],
        datasource: mixed,
      });
    });

    it('switches a panel to Mixed when its only query is replaced with several Dashboard queries', () => {
      mockQueryRunnerState.datasource = prom1;
      mockQueryRunnerState.queries = [{ refId: 'A', datasource: prom1 }];

      dataPane.replaceQuery('A', [cpuPanelQuery, memoryPanelQuery]);

      expect(mockQueryRunner.setState).toHaveBeenCalledTimes(1);
      expect(mockQueryRunner.setState).toHaveBeenCalledWith({
        queries: [cpuPanelQuery, { ...memoryPanelQuery, hide: false }],
        datasource: mixed,
      });
    });

    it.each([
      {
        name: 'its query is replaced with another Dashboard query',
        change: () => dataPane.replaceQuery('A', [memoryPanelQuery]),
      },
      { name: 'its query is hidden', change: () => dataPane.toggleQueryHide('A') },
      { name: 'its query is deleted', change: () => dataPane.deleteQuery('A') },
      { name: 'an expression is added', change: () => dataPane.addQuery({ datasource: expression }) },
    ])('keeps a panel with one Dashboard query on the Dashboard data source when $name', ({ change }) => {
      mockQueryRunnerState.datasource = dashboard;
      mockQueryRunnerState.queries = [cpuPanelQuery];

      change();

      expect(mockQueryRunner.setState).toHaveBeenCalledTimes(1);
      expect(mockQueryRunnerState.datasource).toBe(dashboard);
    });
  });

  describe('resolveUniformDatasource', () => {
    it('should collapse from Mixed when all queries use the same datasource', () => {
      mockQueryRunnerState.datasource = { uid: '-- Mixed --', type: 'mixed' };
      mockQueryRunnerState.queries = [
        { refId: 'A', datasource: { type: 'prometheus', uid: 'prom-1' } },
        { refId: 'B', datasource: { type: 'prometheus', uid: 'prom-1' } },
      ];

      dataPane.updateQueries([...mockQueryRunnerState.queries] as DataQuery[]);

      // First call sets queries, second call collapses from Mixed
      expect(mockQueryRunner.setState).toHaveBeenCalledTimes(2);
      expect(mockQueryRunner.setState).toHaveBeenLastCalledWith({
        datasource: { type: 'prometheus', uid: 'prom-1' },
      });
    });

    it('should not collapse from Mixed when queries use different datasources', () => {
      mockQueryRunnerState.datasource = { uid: '-- Mixed --', type: 'mixed' };
      mockQueryRunnerState.queries = [
        { refId: 'A', datasource: { type: 'prometheus', uid: 'prom-1' } },
        { refId: 'B', datasource: { type: 'graphite', uid: 'graphite-1' } },
      ];

      dataPane.updateQueries([...mockQueryRunnerState.queries] as DataQuery[]);

      // Only the queries update, no collapse
      expect(mockQueryRunner.setState).toHaveBeenCalledTimes(1);
    });

    it('should ignore expression queries when checking for uniform datasource', () => {
      mockQueryRunnerState.datasource = { uid: '-- Mixed --', type: 'mixed' };
      mockQueryRunnerState.queries = [
        { refId: 'A', datasource: { type: 'prometheus', uid: 'prom-1' } },
        { refId: 'B', datasource: { type: '__expr__', uid: '__expr__' } },
        { refId: 'C', datasource: { type: 'prometheus', uid: 'prom-1' } },
      ];

      dataPane.updateQueries([...mockQueryRunnerState.queries] as DataQuery[]);

      expect(mockQueryRunner.setState).toHaveBeenCalledTimes(2);
      expect(mockQueryRunner.setState).toHaveBeenLastCalledWith({
        datasource: { type: 'prometheus', uid: 'prom-1' },
      });
    });

    it('should not collapse when not in Mixed mode', () => {
      mockQueryRunnerState.datasource = { uid: 'prom-1', type: 'prometheus' };
      mockQueryRunnerState.queries = [{ refId: 'A', datasource: { type: 'prometheus', uid: 'prom-1' } }];

      dataPane.updateQueries([...mockQueryRunnerState.queries] as DataQuery[]);

      expect(mockQueryRunner.setState).toHaveBeenCalledTimes(1);
    });

    it('should not collapse when there are no regular queries (only expressions)', () => {
      mockQueryRunnerState.datasource = { uid: '-- Mixed --', type: 'mixed' };
      mockQueryRunnerState.queries = [{ refId: 'A', datasource: { type: '__expr__', uid: '__expr__' } }];

      dataPane.updateQueries([...mockQueryRunnerState.queries] as DataQuery[]);

      expect(mockQueryRunner.setState).toHaveBeenCalledTimes(1);
    });

    it('should collapse after deleteQuery when remaining queries are uniform', () => {
      mockQueryRunnerState.datasource = { uid: '-- Mixed --', type: 'mixed' };
      mockQueryRunnerState.queries = [
        { refId: 'A', datasource: { type: 'prometheus', uid: 'prom-1' } },
        { refId: 'B', datasource: { type: 'graphite', uid: 'graphite-1' } },
      ] as DataQuery[];

      // Simulate deleting query B — after mutateQuery, queries would be just [A]
      // The mock setState doesn't actually update mockQueryRunnerState, so we
      // update it manually to simulate the post-mutation state
      mockQueryRunnerState.queries = [{ refId: 'A', datasource: { type: 'prometheus', uid: 'prom-1' } }] as DataQuery[];

      dataPane.deleteQuery('B');

      expect(mockQueryRunner.setState).toHaveBeenCalledWith({
        datasource: { type: 'prometheus', uid: 'prom-1' },
      });
    });
  });

  /**
   * Tests for resolveDatasourceRef — the synchronous resolution step that runs before
   * loadDatasource. Returns a DataSourceRef to pass into loadDatasource; does NOT mutate
   * queryRunner to avoid bleeding into the dashboard save path.
   *
   * Priority chain (mirrors legacy PanelEditorQueries.componentDidMount):
   *   1. queryRunner.state.datasource already set      → returns undefined (loadDatasource uses it directly)
   *   2. queries[0] has explicit datasource            → returns undefined (same)
   *   3. localStorage has a resolvable datasource UID  → returns that ref
   *   4. localStorage UID is stale / no entry          → returns the configured default ref
   */
  describe('resolveDatasourceRef', () => {
    const promSettings: DataSourceInstanceSettings = {
      uid: 'stored-prom-uid',
      type: 'prometheus',
      name: 'Prometheus Stored',
      access: 'proxy',
      meta: {
        id: 'prometheus',
        name: 'Prometheus',
        type: PluginType.datasource,
        info: {
          author: { name: '' },
          description: '',
          links: [],
          logos: { small: '', large: '' },
          screenshots: [],
          updated: '',
          version: '',
        },
        module: '',
        baseUrl: '',
      },
      readOnly: false,
      jsonData: {},
    };

    const defaultSettings: DataSourceInstanceSettings = {
      ...promSettings,
      uid: 'default-ds-uid',
      name: 'TestData (default)',
      type: 'testdata',
    };

    const mockGetLastUsed = jest.mocked(getLastUsedDatasourceFromStorage);
    let testDataPane: PanelDataPaneNext;

    const callResolveDatasourceRef = () =>
      (
        testDataPane as unknown as {
          resolveDatasourceRef: () => Promise<ReturnType<typeof getDataSourceRef> | undefined>;
        }
      ).resolveDatasourceRef();

    beforeEach(() => {
      mockGetLastUsed.mockReset();

      mockGetDashboardSceneFor.mockReturnValue({ state: { uid: 'test-dashboard-uid' } });

      mockQueryRunnerState.datasource = undefined;
      mockQueryRunnerState.queries = [{ refId: 'A' }]; // No explicit datasource

      testDataPane = new PanelDataPaneNext({
        panelRef: { resolve: () => mockPanel } as SceneObjectRef<VizPanel>,
      });
    });

    it('should return the localStorage datasource ref when it is available and resolvable', async () => {
      mockGetLastUsed.mockReturnValue({ dashboardUid: 'test-dashboard-uid', datasourceUid: promSettings.uid });
      mockGetInstanceSettings.mockImplementation((ref: { uid?: string } | string) => {
        const uid = typeof ref === 'string' ? ref : ref?.uid;
        return uid === promSettings.uid ? promSettings : undefined;
      });

      const result = await callResolveDatasourceRef();

      expect(mockGetLastUsed).toHaveBeenCalledWith('test-dashboard-uid');
      expect(result).toEqual(getDataSourceRef(promSettings));
      expect(mockQueryRunner.setState).not.toHaveBeenCalled();
    });

    it('should return the default datasource ref when the localStorage UID is stale (not found in registry)', async () => {
      mockGetLastUsed.mockReturnValue({ dashboardUid: 'test-dashboard-uid', datasourceUid: 'deleted-or-renamed-uid' });
      mockGetInstanceSettings.mockImplementation((ref: string) => {
        // Stale UID resolves to nothing; default resolves correctly.
        if (ref === config.defaultDatasource) {
          return defaultSettings;
        }
        return undefined;
      });

      const result = await callResolveDatasourceRef();

      expect(result).toEqual(getDataSourceRef(defaultSettings));
      expect(mockQueryRunner.setState).not.toHaveBeenCalled();
    });

    it('should return the default datasource ref when there is no localStorage entry for this dashboard', async () => {
      mockGetLastUsed.mockReturnValue(undefined);
      mockGetInstanceSettings.mockImplementation((ref: string) => {
        if (ref === config.defaultDatasource) {
          return defaultSettings;
        }
        return undefined;
      });

      const result = await callResolveDatasourceRef();

      expect(result).toEqual(getDataSourceRef(defaultSettings));
      expect(mockQueryRunner.setState).not.toHaveBeenCalled();
    });

    it('should return undefined when queryRunner already has a datasource set', async () => {
      mockQueryRunnerState.datasource = { uid: 'already-set-uid', type: 'prometheus' };

      const result = await callResolveDatasourceRef();

      expect(result).toBeUndefined();
      expect(mockGetLastUsed).not.toHaveBeenCalled();
      expect(mockQueryRunner.setState).not.toHaveBeenCalled();
    });

    it('should return undefined when the first query already has an explicit datasource', async () => {
      mockQueryRunnerState.datasource = undefined;
      mockQueryRunnerState.queries = [{ refId: 'A', datasource: { uid: 'prom-uid', type: 'prometheus' } }];

      const result = await callResolveDatasourceRef();

      // loadDatasource will infer the datasource from queries[0] — no need to resolve here.
      expect(result).toBeUndefined();
      expect(mockGetLastUsed).not.toHaveBeenCalled();
      expect(mockQueryRunner.setState).not.toHaveBeenCalled();
    });

    it('should use the dashboard uid as the localStorage key (empty string for unsaved dashboards)', async () => {
      mockGetDashboardSceneFor.mockReturnValue({ state: { uid: '' } });
      mockGetLastUsed.mockReturnValue(undefined);
      mockGetInstanceSettings.mockReturnValue(defaultSettings);

      const result = await callResolveDatasourceRef();

      expect(mockGetLastUsed).toHaveBeenCalledWith('');
      // Falls back to default — editor should still open, not break
      expect(result).toEqual(getDataSourceRef(defaultSettings));
      expect(mockQueryRunner.setState).not.toHaveBeenCalled();
    });

    describe('integration with loadDatasource', () => {
      beforeEach(() => {
        jest.mocked(storeLastUsedDataSourceInLocalStorage).mockImplementation(jest.fn());
      });

      const callLoadDatasource = (resolvedRef?: ReturnType<typeof getDataSourceRef>) =>
        (
          testDataPane as unknown as {
            loadDatasource: (ref?: ReturnType<typeof getDataSourceRef>) => Promise<void>;
          }
        ).loadDatasource(resolvedRef);

      it('should load the default datasource when the panel has no datasource and localStorage has no entry (original bug scenario)', async () => {
        // Exact conditions that triggered "Failed to load datasource for this query":
        // - queryRunner has no datasource (saved with default / never explicitly set)
        // - no query-level datasource either
        // - no localStorage entry for this dashboard
        // Without resolveDatasourceRef passing a resolved ref into loadDatasource, loadDatasource
        // had nothing to load and silently left panelDsSettings undefined, causing the error.
        mockQueryRunnerState.datasource = undefined;
        mockQueryRunnerState.queries = [{ refId: 'A' }];
        mockGetLastUsed.mockReturnValue(undefined);

        const defaultDatasource = { uid: defaultSettings.uid, type: defaultSettings.type };

        mockGetDataSourceInstance.mockResolvedValue(defaultDatasource);
        mockGetInstanceSettings.mockImplementation((ref: string | { uid?: string }) => {
          const uid = typeof ref === 'string' ? ref : ref?.uid;
          return uid === defaultSettings.uid || ref === config.defaultDatasource ? defaultSettings : undefined;
        });

        const resolvedRef = await callResolveDatasourceRef();
        await callLoadDatasource(resolvedRef);

        expect(testDataPane.state.datasource).toBe(defaultDatasource);
        expect(testDataPane.state.dsSettings).toBe(defaultSettings);
        expect(testDataPane.state.dsError).toBeUndefined();
        // queryRunner must remain untouched — no bleed into the save path
        expect(mockQueryRunner.setState).not.toHaveBeenCalled();
      });

      it('should result in a loaded datasource after resolveDatasourceRef + loadDatasource when localStorage has a valid entry', async () => {
        const promDatasource = { uid: promSettings.uid, type: promSettings.type };

        mockGetLastUsed.mockReturnValue({ dashboardUid: 'test-dashboard-uid', datasourceUid: promSettings.uid });

        mockGetDataSourceInstance.mockResolvedValue(promDatasource);
        mockGetInstanceSettings.mockReturnValue(promSettings);

        const resolvedRef = await callResolveDatasourceRef();
        await callLoadDatasource(resolvedRef);

        expect(testDataPane.state.datasource).toBe(promDatasource);
        expect(testDataPane.state.dsSettings).toBe(promSettings);
        expect(testDataPane.state.dsError).toBeUndefined();
        // queryRunner must remain untouched — no bleed into the save path
        expect(mockQueryRunner.setState).not.toHaveBeenCalled();
      });
    });
  });

  /**
   * Tests for loadDatasource — the async step that loads the datasource plugin
   * and sets it on PanelDataPaneNext state so the query editor can render.
   */
  describe('loadDatasource', () => {
    const promSettings: DataSourceInstanceSettings = {
      uid: 'prom-uid',
      type: 'prometheus',
      name: 'Prometheus',
      access: 'proxy',
      meta: {
        id: 'prometheus',
        name: 'Prometheus',
        type: PluginType.datasource,
        info: {
          author: { name: '' },
          description: '',
          links: [],
          logos: { small: '', large: '' },
          screenshots: [],
          updated: '',
          version: '',
        },
        module: '',
        baseUrl: '',
      },
      readOnly: false,
      jsonData: {},
    };

    const defaultSettings: DataSourceInstanceSettings = {
      ...promSettings,
      uid: 'default-uid',
      name: 'TestData (default)',
      type: 'testdata',
    };

    const mixedSettings: DataSourceInstanceSettings = {
      ...promSettings,
      uid: '-- Mixed --',
      name: 'Mixed',
      type: 'mixed',
      meta: { ...promSettings.meta, id: 'mixed', name: 'Mixed', mixed: true },
    };

    const promDatasource = { uid: 'prom-uid', type: 'prometheus' };
    const defaultDatasource = { uid: 'default-uid', type: 'testdata' };

    let testDataPane: PanelDataPaneNext;

    const callLoadDatasource = () =>
      (testDataPane as unknown as { loadDatasource: () => Promise<void> }).loadDatasource();

    beforeEach(() => {
      mockGetDataSourceInstance.mockReset();
      mockGetInstanceSettings.mockReset();

      jest.mocked(storeLastUsedDataSourceInLocalStorage).mockImplementation(jest.fn());

      testDataPane = new PanelDataPaneNext({
        panelRef: { resolve: () => mockPanel } as SceneObjectRef<VizPanel>,
      });
    });

    it('should load the datasource and set state when everything resolves correctly', async () => {
      mockQueryRunnerState.datasource = { uid: 'prom-uid', type: 'prometheus' };
      mockGetDataSourceInstance.mockResolvedValue(promDatasource);
      mockGetInstanceSettings.mockReturnValue(promSettings);

      await callLoadDatasource();

      expect(testDataPane.state.datasource).toBe(promDatasource);
      expect(testDataPane.state.dsSettings).toBe(promSettings);
      expect(testDataPane.state.dsError).toBeUndefined();
    });

    it('loads a section-scoped variable datasource by forwarding the panel scene scope', async () => {
      const variableRef = { uid: '${metrics_source}', type: 'prometheus' };
      mockQueryRunnerState.datasource = variableRef;

      const resolvesWithScope = (ref: { uid?: string } | undefined, scopedVars: unknown) =>
        ref?.uid === variableRef.uid && Boolean((scopedVars as { __sceneObject?: unknown } | undefined)?.__sceneObject);

      mockGetDataSourceInstance.mockImplementation((ref: { uid?: string } | undefined, scopedVars: unknown) =>
        resolvesWithScope(ref, scopedVars)
          ? Promise.resolve(promDatasource)
          : Promise.reject(new Error('Datasource not found'))
      );
      mockGetInstanceSettings.mockImplementation((ref: { uid?: string } | undefined, scopedVars: unknown) =>
        resolvesWithScope(ref, scopedVars) ? promSettings : undefined
      );

      await callLoadDatasource();

      expect(testDataPane.state.datasource).toBe(promDatasource);
      expect(testDataPane.state.dsSettings).toBe(promSettings);
      expect(testDataPane.state.dsError).toBeUndefined();
    });

    it('should store the datasource in localStorage after a successful load', async () => {
      const mockStore = jest.mocked(storeLastUsedDataSourceInLocalStorage);
      mockQueryRunnerState.datasource = { uid: 'prom-uid', type: 'prometheus' };
      mockGetDataSourceInstance.mockResolvedValue(promDatasource);
      mockGetInstanceSettings.mockReturnValue(promSettings);

      await callLoadDatasource();

      expect(mockStore).toHaveBeenCalled();
    });

    it('should fall back to the default datasource when the primary load throws', async () => {
      mockQueryRunnerState.datasource = { uid: 'deleted-uid', type: 'prometheus' };

      mockGetDataSourceInstance.mockImplementation((ref: { uid?: string }) => {
        if (ref?.uid === 'deleted-uid') {
          return Promise.reject(new Error('Datasource not found'));
        }
        return Promise.resolve(defaultDatasource);
      });
      mockGetInstanceSettings.mockReturnValue(defaultSettings);

      const consoleErrorSpy = jest.spyOn(console, 'error').mockImplementation();
      await callLoadDatasource();
      consoleErrorSpy.mockRestore();

      // Should recover gracefully with the default datasource
      expect(testDataPane.state.datasource).toBe(defaultDatasource);
      expect(testDataPane.state.dsSettings).toBe(defaultSettings);
      expect(testDataPane.state.dsError).toBeUndefined();
    });

    it('should not call queryRunner.setState in the fallback path (avoids triggering a second loadDatasource via the subscription)', async () => {
      mockQueryRunnerState.datasource = { uid: 'deleted-uid', type: 'prometheus' };

      mockGetDataSourceInstance.mockImplementation((ref: { uid?: string }) => {
        if (ref?.uid === 'deleted-uid') {
          return Promise.reject(new Error('Datasource not found'));
        }
        return Promise.resolve(defaultDatasource);
      });
      mockGetInstanceSettings.mockReturnValue(defaultSettings);

      const consoleErrorSpy = jest.spyOn(console, 'error').mockImplementation();
      await callLoadDatasource();
      consoleErrorSpy.mockRestore();

      expect(mockQueryRunner.setState).not.toHaveBeenCalled();
    });

    it('should attempt the default fallback when get() succeeds but getInstanceSettings() returns undefined', async () => {
      mockQueryRunnerState.datasource = { uid: 'prom-uid', type: 'prometheus' };
      mockGetDataSourceInstance.mockResolvedValue(promDatasource);
      // Settings missing from registry — e.g. plugin not registered
      mockGetInstanceSettings.mockImplementation((ref: { uid?: string } | string) => {
        const uid = typeof ref === 'string' ? ref : ref?.uid;
        if (uid === config.defaultDatasource) {
          return defaultSettings;
        }
        return undefined;
      });

      const consoleErrorSpy = jest.spyOn(console, 'error').mockImplementation();
      // mockGetDataSourceInstance resolves for both primary and default
      mockGetDataSourceInstance.mockImplementation((ref: { uid?: string } | string | undefined) => {
        const uid = typeof ref === 'string' ? ref : (ref as { uid?: string })?.uid;
        return uid === 'prom-uid' ? Promise.resolve(promDatasource) : Promise.resolve(defaultDatasource);
      });

      await callLoadDatasource();
      consoleErrorSpy.mockRestore();

      // Should recover with the default datasource rather than staying broken
      expect(testDataPane.state.datasource).toBe(defaultDatasource);
      expect(testDataPane.state.dsSettings).toBe(defaultSettings);
      expect(testDataPane.state.dsError).toBeUndefined();
    });

    it('should set dsError and clear datasource when both primary and default fail', async () => {
      mockQueryRunnerState.datasource = { uid: 'deleted-uid', type: 'prometheus' };
      const primaryError = new Error('Primary DS not found');
      mockGetDataSourceInstance.mockRejectedValue(primaryError);

      const consoleErrorSpy = jest.spyOn(console, 'error').mockImplementation();
      await callLoadDatasource();
      consoleErrorSpy.mockRestore();

      expect(testDataPane.state.datasource).toBeUndefined();
      expect(testDataPane.state.dsSettings).toBeUndefined();
      expect(testDataPane.state.dsError).toBe(primaryError);
    });

    it('should keep the quotes in the settings-not-found message when the default also fails', async () => {
      mockQueryRunnerState.datasource = { uid: 'deleted-uid', type: 'prometheus' };
      mockGetDataSourceInstance.mockResolvedValueOnce(promDatasource).mockRejectedValueOnce(new Error('No default'));
      mockGetInstanceSettings.mockReturnValue(undefined);

      const consoleErrorSpy = jest.spyOn(console, 'error').mockImplementation();
      await callLoadDatasource();
      consoleErrorSpy.mockRestore();

      expect(testDataPane.state.dsError?.message).toContain(
        'Datasource settings not found for uid: {"uid":"deleted-uid"'
      );
    });

    it('should set a generic dsError when the primary rejects with a non-Error and the default fails', async () => {
      mockQueryRunnerState.datasource = { uid: 'deleted-uid', type: 'prometheus' };
      mockGetDataSourceInstance.mockRejectedValue('boom');

      const consoleErrorSpy = jest.spyOn(console, 'error').mockImplementation();
      await callLoadDatasource();
      consoleErrorSpy.mockRestore();

      expect(testDataPane.state.dsError?.message).toBe('Failed to load datasource');
    });

    it('should handle a Mixed panel datasource and reflect meta.mixed in state', async () => {
      mockQueryRunnerState.datasource = { uid: '-- Mixed --', type: 'mixed' };
      const mixedDatasource = { uid: '-- Mixed --', type: 'mixed' };
      mockGetDataSourceInstance.mockResolvedValue(mixedDatasource);
      mockGetInstanceSettings.mockReturnValue(mixedSettings);

      await callLoadDatasource();

      expect(testDataPane.state.dsSettings?.meta.mixed).toBe(true);
      expect(testDataPane.state.dsError).toBeUndefined();
    });

    it('should do nothing and clear state when there is no datasource to load', async () => {
      // Both queryRunner.state.datasource and queries[0].datasource are null
      mockQueryRunnerState.datasource = undefined;
      mockQueryRunnerState.queries = [{ refId: 'A' }];

      await callLoadDatasource();

      expect(mockGetDataSourceInstance).not.toHaveBeenCalled();
      expect(testDataPane.state.datasource).toBeUndefined();
      expect(testDataPane.state.dsSettings).toBeUndefined();
      expect(testDataPane.state.dsError).toBeUndefined();
    });

    it('should use queries[0].datasource when queryRunner.state.datasource is null', async () => {
      mockQueryRunnerState.datasource = undefined;
      mockQueryRunnerState.queries = [{ refId: 'A', datasource: { uid: 'prom-uid', type: 'prometheus' } }];
      mockGetDataSourceInstance.mockResolvedValue(promDatasource);
      mockGetInstanceSettings.mockReturnValue(promSettings);

      await callLoadDatasource();

      expect(mockGetDataSourceInstance).toHaveBeenCalledWith(
        { uid: 'prom-uid', type: 'prometheus' },
        expect.objectContaining({ __sceneObject: expect.anything() })
      );
      expect(testDataPane.state.datasource).toBe(promDatasource);
    });

    describe('when loads overlap', () => {
      const promRef = { uid: 'prom-uid', type: 'prometheus' };
      const mixedRef = { uid: '-- Mixed --', type: 'mixed' };
      const mixedDatasource = { uid: '-- Mixed --', type: 'mixed' };

      const flush = () => new Promise((resolve) => setTimeout(resolve, 0));

      function defer() {
        let resolve: (value: unknown) => void = () => {};
        let reject: (reason: unknown) => void = () => {};
        const promise = new Promise((res, rej) => {
          resolve = res;
          reject = rej;
        });
        return { promise, resolve, reject };
      }

      const uidOf = (ref: { uid?: string } | string | undefined) => (typeof ref === 'string' ? ref : ref?.uid);

      function loadInstances(
        promLoad: Promise<unknown>,
        defaultLoad: Promise<unknown> = Promise.resolve(defaultDatasource)
      ) {
        mockGetDataSourceInstance.mockImplementation((ref: { uid?: string } | string | undefined) => {
          const uid = uidOf(ref);
          if (uid === promRef.uid) {
            return promLoad;
          }
          return uid === mixedRef.uid ? Promise.resolve(mixedDatasource) : defaultLoad;
        });
      }

      let onRunnerStateChange: ((state: unknown, previousState: unknown) => void) | undefined;

      function listenToRunner() {
        jest.mocked(mockQueryRunner.subscribeToState).mockImplementationOnce((handler) => {
          onRunnerStateChange = handler as unknown as typeof onRunnerStateChange;
          return { unsubscribe: jest.fn() };
        });
      }

      beforeEach(() => {
        onRunnerStateChange = undefined;
        mockGetInstanceSettings.mockImplementation((ref: { uid?: string } | string | undefined) => {
          const uid = uidOf(ref);
          if (uid === promSettings.uid) {
            return promSettings;
          }
          return uid === mixedSettings.uid ? mixedSettings : defaultSettings;
        });
      });

      afterEach(() => {
        jest.mocked(mockQueryRunner.setState).mockReset();
      });

      it('keeps the newest data source when an older load finishes last', async () => {
        const promLoad = defer();
        loadInstances(promLoad.promise);

        mockQueryRunnerState.datasource = promRef;
        const olderLoad = callLoadDatasource();
        mockQueryRunnerState.datasource = mixedRef;
        await callLoadDatasource();
        promLoad.resolve(promDatasource);
        await olderLoad;

        expect(testDataPane.state.datasource).toBe(mixedDatasource);
        expect(testDataPane.state.dsSettings).toBe(mixedSettings);
        expect(storeLastUsedDataSourceInLocalStorage).toHaveBeenCalledTimes(1);
        expect(storeLastUsedDataSourceInLocalStorage).toHaveBeenCalledWith(getDataSourceRef(mixedSettings));
      });

      it('keeps the editor cleared when an older load finishes after the runner is left with nothing to load', async () => {
        const promLoad = defer();
        loadInstances(promLoad.promise);

        mockQueryRunnerState.datasource = promRef;
        const olderLoad = callLoadDatasource();
        mockQueryRunnerState.datasource = undefined;
        await callLoadDatasource();
        promLoad.resolve(promDatasource);
        await olderLoad;

        expect(testDataPane.state.datasource).toBeUndefined();
        expect(testDataPane.state.dsSettings).toBeUndefined();
        expect(storeLastUsedDataSourceInLocalStorage).not.toHaveBeenCalled();
      });

      it('ignores an older load that fails after a newer one has loaded', async () => {
        const promLoad = defer();
        loadInstances(promLoad.promise);

        mockQueryRunnerState.datasource = promRef;
        const olderLoad = callLoadDatasource();
        mockQueryRunnerState.datasource = mixedRef;
        await callLoadDatasource();
        promLoad.reject(new Error('Datasource not found'));
        await olderLoad;

        expect(testDataPane.state.datasource).toBe(mixedDatasource);
        expect(testDataPane.state.dsSettings).toBe(mixedSettings);
        expect(testDataPane.state.dsError).toBeUndefined();
      });

      it.each([
        { outcome: 'loads', settle: (load: ReturnType<typeof defer>) => load.resolve(defaultDatasource) },
        { outcome: 'fails', settle: (load: ReturnType<typeof defer>) => load.reject(new Error('No default')) },
      ])(
        'ignores the default fallback of an older load that $outcome after a newer one has loaded',
        async ({ settle }) => {
          const defaultLoad = defer();
          loadInstances(Promise.reject(new Error('Datasource not found')), defaultLoad.promise);
          const consoleErrorSpy = jest.spyOn(console, 'error').mockImplementation();

          mockQueryRunnerState.datasource = promRef;
          const olderLoad = callLoadDatasource();
          await flush();
          expect(mockGetDataSourceInstance).toHaveBeenLastCalledWith(config.defaultDatasource, undefined);
          mockQueryRunnerState.datasource = mixedRef;
          await callLoadDatasource();
          settle(defaultLoad);
          await olderLoad;
          consoleErrorSpy.mockRestore();

          expect(testDataPane.state.datasource).toBe(mixedDatasource);
          expect(testDataPane.state.dsSettings).toBe(mixedSettings);
          expect(testDataPane.state.dsError).toBeUndefined();
        }
      );

      it('does not let the load started on activation overwrite the data source the runner moved to', async () => {
        const defaultLoad = defer();
        loadInstances(Promise.resolve(promDatasource), defaultLoad.promise);
        mockGetDashboardSceneFor.mockReturnValue({ state: { uid: 'dashboard-uid' } });
        jest.mocked(getLastUsedDatasourceFromStorage).mockReturnValue(undefined);
        listenToRunner();
        mockQueryRunnerState.datasource = undefined;
        mockQueryRunnerState.queries = [{ refId: 'A' }];

        testDataPane.activate();
        await flush();
        expect(mockGetDataSourceInstance).toHaveBeenLastCalledWith(
          getDataSourceRef(defaultSettings),
          expect.anything()
        );
        mockQueryRunnerState.datasource = mixedRef;
        onRunnerStateChange?.({ ...mockQueryRunnerState }, { ...mockQueryRunnerState, datasource: undefined });
        await flush();
        defaultLoad.resolve(defaultDatasource);
        await flush();

        expect(testDataPane.state.datasource).toBe(mixedDatasource);
        expect(testDataPane.state.dsSettings).toBe(mixedSettings);
      });

      it('keeps the editor on Mixed when the panel moves to another data source and then to Mixed in one go', async () => {
        const promLoad = defer();
        loadInstances(promLoad.promise);
        listenToRunner();
        jest.mocked(mockQueryRunner.setState).mockImplementation((update) => {
          const previousState = { ...mockQueryRunnerState };
          Object.assign(mockQueryRunnerState, update);
          onRunnerStateChange?.({ ...mockQueryRunnerState }, previousState);
        });
        const defaultRef = { uid: 'default-uid', type: 'testdata' };
        mockQueryRunnerState.datasource = defaultRef;
        mockQueryRunnerState.queries = [{ refId: 'A', datasource: defaultRef }];

        testDataPane.activate();
        await flush();
        testDataPane.updateSelectedQuery({ refId: 'A', datasource: promRef }, 'A');
        testDataPane.addQuery({ datasource: { uid: 'loki-uid', type: 'loki' } }, 'A');
        await flush();
        promLoad.resolve(promDatasource);
        await flush();

        expect(mockQueryRunnerState.datasource).toEqual({ type: 'mixed', uid: '-- Mixed --' });
        expect(testDataPane.state.datasource).toBe(mixedDatasource);
        expect(testDataPane.state.dsSettings).toBe(mixedSettings);
      });
    });
  });

  /**
   * Tests for changeDataSource — the method that handles per-query datasource switching
   * and the transition to Mixed mode when queries start using different datasources.
   *
   * The two most critical behaviors:
   * 1. Orphan stamping: when transitioning to Mixed, any query without an explicit
   *    datasource must have the current panel datasource frozen onto it. Without this,
   *    that query would be in a Mixed panel with no way to edit it.
   * 2. Safe fallback ref: when currentPanelDsRef is null during the Mixed transition,
   *    the default datasource is used instead of crashing.
   */
  describe('changeDataSource', () => {
    const promSettings: DataSourceInstanceSettings = {
      uid: 'prom-uid',
      type: 'prometheus',
      name: 'Prometheus',
      access: 'proxy',
      meta: {
        id: 'prometheus',
        name: 'Prometheus',
        type: PluginType.datasource,
        info: {
          author: { name: '' },
          description: '',
          links: [],
          logos: { small: '', large: '' },
          screenshots: [],
          updated: '',
          version: '',
        },
        module: '',
        baseUrl: '',
      },
      readOnly: false,
      jsonData: {},
    };

    const lokiSettings: DataSourceInstanceSettings = {
      ...promSettings,
      uid: 'loki-uid',
      name: 'Loki',
      type: 'loki',
      meta: { ...promSettings.meta, id: 'loki', name: 'Loki' },
    };

    const defaultSettings: DataSourceInstanceSettings = {
      ...promSettings,
      uid: 'default-uid',
      name: 'Default DS',
      type: 'testdata',
    };

    // A second prometheus instance — same type, different UID. Used in tests that want to
    // trigger the Mixed transition WITHOUT the getDefaultQuery path (same type = no reset).
    const promInstance2Settings: DataSourceInstanceSettings = {
      ...promSettings,
      uid: 'prom-uid-2',
      name: 'Prometheus 2',
    };

    let testDataPane: PanelDataPaneNext;

    beforeEach(() => {
      mockGetDataSourceInstance.mockReset();
      mockGetInstanceSettings.mockReset();
      // Default: return an empty DS api object. Tests that need getDefaultQuery override this.
      mockGetDataSourceInstance.mockResolvedValue({});

      testDataPane = new PanelDataPaneNext({
        panelRef: { resolve: () => mockPanel } as SceneObjectRef<VizPanel>,
      });
    });

    it('should transition the panel to Mixed mode when changing a query datasource for the first time', async () => {
      // Use same type (prometheus → prometheus-2) so the getDefaultQuery branch is skipped.
      mockQueryRunnerState.datasource = { uid: 'prom-uid', type: 'prometheus' };
      mockQueryRunnerState.queries = [
        { refId: 'A', datasource: { uid: 'prom-uid', type: 'prometheus' } },
        { refId: 'B', datasource: { uid: 'prom-uid', type: 'prometheus' } },
      ];

      mockGetInstanceSettings.mockReturnValue(promInstance2Settings);

      await testDataPane.changeDataSource({ uid: 'prom-uid-2', type: 'prometheus' }, 'A');

      expect(mockQueryRunner.setState).toHaveBeenCalledWith(
        expect.objectContaining({
          datasource: { type: 'mixed', uid: '-- Mixed --' },
        })
      );
    });

    it('should stamp the current panel datasource onto orphaned queries when transitioning to Mixed', async () => {
      // Query A is being changed; Query B has no explicit datasource (orphan); Query C has one.
      // When we go Mixed, B must get the panel's prom ds stamped onto it.
      // Uses same type (prom → prom-2) to avoid the getDefaultQuery path.
      mockQueryRunnerState.datasource = { uid: 'prom-uid', type: 'prometheus' };
      mockQueryRunnerState.queries = [
        { refId: 'A', datasource: { uid: 'prom-uid', type: 'prometheus' } }, // being changed
        { refId: 'B' }, // orphan — no explicit datasource
        { refId: 'C', datasource: { uid: 'loki-uid', type: 'loki' } }, // already explicit
      ];

      mockGetInstanceSettings.mockImplementation((ref: { uid?: string } | string) => {
        const uid = typeof ref === 'string' ? ref : ref?.uid;
        if (uid === 'prom-uid-2') {
          return promInstance2Settings;
        }
        if (uid === 'loki-uid') {
          return lokiSettings;
        }
        return promSettings;
      });

      await testDataPane.changeDataSource({ uid: 'prom-uid-2', type: 'prometheus' }, 'A');

      const setStateCall = (mockQueryRunner.setState as jest.Mock).mock.calls.find(
        ([args]) => args.datasource?.uid === '-- Mixed --'
      );

      expect(setStateCall).toBeDefined();
      const { queries } = setStateCall![0];

      // Query A: updated to prom-uid-2
      expect(queries.find((q: DataQuery) => q.refId === 'A').datasource).toEqual({
        uid: 'prom-uid-2',
        type: 'prometheus',
      });
      // Query B: stamped with the panel's prometheus datasource (was orphaned)
      expect(queries.find((q: DataQuery) => q.refId === 'B').datasource).toEqual({
        uid: 'prom-uid',
        type: 'prometheus',
      });
      // Query C: unchanged — it already had an explicit datasource
      expect(queries.find((q: DataQuery) => q.refId === 'C').datasource).toEqual({
        uid: 'loki-uid',
        type: 'loki',
      });
    });

    it('should not re-transition when the panel is already Mixed', async () => {
      // Panel is already Mixed; query A switches from prom → prom-2 (same type, no getDefaultQuery).
      mockQueryRunnerState.datasource = { uid: '-- Mixed --', type: 'mixed' };
      mockQueryRunnerState.queries = [
        { refId: 'A', datasource: { uid: 'prom-uid', type: 'prometheus' } },
        { refId: 'B', datasource: { uid: 'loki-uid', type: 'loki' } },
      ];

      mockGetInstanceSettings.mockReturnValue(promInstance2Settings);

      await testDataPane.changeDataSource({ uid: 'prom-uid-2', type: 'prometheus' }, 'A');

      const setStateCalls = (mockQueryRunner.setState as jest.Mock).mock.calls;
      // Should not set datasource to Mixed again (it's already Mixed)
      const mixedTransitionCall = setStateCalls.find(([args]) => args.datasource?.uid === '-- Mixed --');
      expect(mixedTransitionCall).toBeUndefined();

      // Should only update the target query
      const queriesUpdateCall = setStateCalls.find(([args]) => args.queries);
      expect(queriesUpdateCall).toBeDefined();
      const { queries } = queriesUpdateCall![0];
      expect(queries.find((q: DataQuery) => q.refId === 'A').datasource?.uid).toBe('prom-uid-2');
      expect(queries.find((q: DataQuery) => q.refId === 'B').datasource?.uid).toBe('loki-uid');
    });

    it('should apply getDefaultQuery when switching to a different datasource type', async () => {
      mockQueryRunnerState.datasource = { uid: 'prom-uid', type: 'prometheus' };
      mockQueryRunnerState.queries = [
        { refId: 'A', datasource: { uid: 'prom-uid', type: 'prometheus' }, expr: 'rate(requests[5m])' },
      ];

      // Different type (prom → loki) triggers the getDefaultQuery path.
      const lokiApi = {
        getDefaultQuery: jest.fn().mockReturnValue({ logQL: '', maxLines: 1000 }),
      };
      mockGetDataSourceInstance.mockResolvedValue(lokiApi);

      mockGetInstanceSettings.mockImplementation((ref: { uid?: string } | string) => {
        const uid = typeof ref === 'string' ? ref : ref?.uid;
        return uid === 'loki-uid' ? lokiSettings : promSettings;
      });

      await testDataPane.changeDataSource({ uid: 'loki-uid', type: 'loki' }, 'A');

      // find the Mixed setState call (if panel was not Mixed before, it transitions now)
      const allSetStateCalls = (mockQueryRunner.setState as jest.Mock).mock.calls;
      const queriesCall = allSetStateCalls.find(([args]) => args.queries);
      expect(queriesCall).toBeDefined();
      const queryA = queriesCall![0].queries.find((q: DataQuery) => q.refId === 'A');

      // Default query fields from the new DS are merged in. Note: because targetQuery is spread
      // AFTER getDefaultQuery(), type-specific fields from the old query (e.g. expr) survive
      // alongside the new defaults (e.g. logQL). The new DS plugin uses logQL and ignores expr.
      expect(queryA.logQL).toBe('');
      expect(queryA.maxLines).toBe(1000);
      expect(queryA.datasource?.uid).toBe('loki-uid');
    });

    it('should preserve the query model when switching to the same datasource type', async () => {
      mockQueryRunnerState.datasource = { uid: 'prom-uid', type: 'prometheus' };
      mockQueryRunnerState.queries = [
        { refId: 'A', datasource: { uid: 'prom-uid', type: 'prometheus' }, expr: 'rate(requests[5m])' },
      ];

      mockGetInstanceSettings.mockImplementation((ref: { uid?: string } | string) => {
        const uid = typeof ref === 'string' ? ref : ref?.uid;
        return uid === 'prom-uid-2' ? promInstance2Settings : promSettings;
      });

      await testDataPane.changeDataSource({ uid: 'prom-uid-2', type: 'prometheus' }, 'A');

      // getDefaultQuery should NOT have been called (same type, no default query reset)
      expect(mockGetDataSourceInstance).not.toHaveBeenCalled();

      const setStateCall = (mockQueryRunner.setState as jest.Mock).mock.calls.find(([args]) => args.queries);
      const queryA = setStateCall![0].queries.find((q: DataQuery) => q.refId === 'A');

      // PromQL expression preserved, only datasource ref updated
      expect(queryA.expr).toBe('rate(requests[5m])');
      expect(queryA.datasource?.uid).toBe('prom-uid-2');
    });

    it('should use the default datasource as the freeze-ref for orphans when currentPanelDsRef is null', async () => {
      // Scenario: panel has no explicit datasource (null), but a query datasource change is triggered.
      // The fallbackDsRef must not crash — it should use config.defaultDatasource instead.
      // Uses same type (prom → prom-2) to avoid the getDefaultQuery path.
      mockQueryRunnerState.datasource = undefined; // null panel-level ds
      mockQueryRunnerState.queries = [
        { refId: 'A', datasource: { uid: 'prom-uid', type: 'prometheus' } }, // being changed
        { refId: 'B' }, // orphan
      ];

      const originalDefault = config.defaultDatasource;
      config.defaultDatasource = 'default-uid';

      mockGetInstanceSettings.mockImplementation((ref: { uid?: string } | string) => {
        const uid = typeof ref === 'string' ? ref : ref?.uid;
        if (uid === 'prom-uid-2') {
          return promInstance2Settings;
        }
        if (uid === 'default-uid') {
          return defaultSettings;
        }
        return promSettings;
      });

      try {
        await testDataPane.changeDataSource({ uid: 'prom-uid-2', type: 'prometheus' }, 'A');
      } finally {
        config.defaultDatasource = originalDefault;
      }

      const setStateCall = (mockQueryRunner.setState as jest.Mock).mock.calls.find(
        ([args]) => args.datasource?.uid === '-- Mixed --'
      );
      expect(setStateCall).toBeDefined();

      const queryB = setStateCall![0].queries.find((q: DataQuery) => q.refId === 'B');
      // Orphan B should be stamped with the default datasource (not null/undefined)
      expect(queryB.datasource?.uid).toBe('default-uid');
    });

    it('should set dsError when the target datasource cannot be found in the registry', async () => {
      mockQueryRunnerState.datasource = { uid: 'prom-uid', type: 'prometheus' };
      mockQueryRunnerState.queries = [{ refId: 'A', datasource: { uid: 'prom-uid', type: 'prometheus' } }];

      mockGetInstanceSettings.mockReturnValue(undefined); // not found

      await testDataPane.changeDataSource({ uid: 'nonexistent-uid', type: 'unknown' }, 'A');

      expect(testDataPane.state.dsError).toBeInstanceOf(Error);
      expect(testDataPane.state.dsError?.message).toBe('Datasource not found: nonexistent-uid');
      // queryRunner must not have been touched — the change never went through
      expect(mockQueryRunner.setState).not.toHaveBeenCalled();
      expect(mockQueryRunner.runQueries).not.toHaveBeenCalled();
    });

    it('should clear dsError after a subsequent successful datasource change', async () => {
      mockQueryRunnerState.datasource = { uid: 'prom-uid', type: 'prometheus' };
      mockQueryRunnerState.queries = [{ refId: 'A', datasource: { uid: 'prom-uid', type: 'prometheus' } }];

      mockGetInstanceSettings.mockReturnValueOnce(undefined);

      await testDataPane.changeDataSource({ uid: 'nonexistent-uid', type: 'unknown' }, 'A');

      expect(testDataPane.state.dsError).toBeInstanceOf(Error);

      mockGetInstanceSettings.mockReturnValue(promInstance2Settings);

      await testDataPane.changeDataSource({ uid: 'prom-uid-2', type: 'prometheus' }, 'A');

      expect(testDataPane.state.dsError).toBeUndefined();
    });

    it('should set dsError and not update queries when get() fails during a type-change DS switch', async () => {
      mockQueryRunnerState.datasource = { uid: 'prom-uid', type: 'prometheus' };
      mockQueryRunnerState.queries = [{ refId: 'A', datasource: { uid: 'prom-uid', type: 'prometheus' } }];

      // First call: look up the new target (loki). Second call: look up the previous query DS (prom).
      // The type mismatch triggers shouldUseDefaultQuery=true, which calls get() — which then rejects.
      mockGetInstanceSettings
        .mockReturnValueOnce({ ...lokiSettings, name: 'Loki & "prod"' })
        .mockReturnValueOnce(promSettings);
      mockGetDataSourceInstance.mockRejectedValue(new Error('Plugin not found'));

      await testDataPane.changeDataSource({ uid: 'loki-uid', type: 'loki' }, 'A');

      expect(testDataPane.state.dsError).toBeInstanceOf(Error);
      expect(testDataPane.state.dsError?.message).toBe('Failed to load datasource: Loki & "prod"');
      expect(mockQueryRunner.setState).not.toHaveBeenCalled();
      expect(mockQueryRunner.runQueries).not.toHaveBeenCalled();
    });

    it('should run queries after the datasource change', async () => {
      mockQueryRunnerState.datasource = { uid: 'prom-uid', type: 'prometheus' };
      mockQueryRunnerState.queries = [{ refId: 'A', datasource: { uid: 'prom-uid', type: 'prometheus' } }];

      mockGetInstanceSettings.mockReturnValue(promInstance2Settings);

      await testDataPane.changeDataSource({ uid: 'prom-uid-2', type: 'prometheus' }, 'A');

      expect(mockQueryRunner.runQueries).toHaveBeenCalled();
    });
  });

  describe('duplicateQuery', () => {
    it('inserts a copy with a new refId directly after the original', () => {
      mockQueryRunnerState.queries = [
        { refId: 'A', datasource: { type: 'testdata', uid: 'td-1' }, scenarioId: 'random_walk' },
        { refId: 'B', datasource: { type: 'testdata', uid: 'td-1' } },
      ];

      dataPane.duplicateQuery('A');

      expect(mockQueryRunner.setState).toHaveBeenCalledWith({
        queries: [
          { refId: 'A', datasource: { type: 'testdata', uid: 'td-1' }, scenarioId: 'random_walk' },
          { refId: 'C', datasource: { type: 'testdata', uid: 'td-1' }, scenarioId: 'random_walk' },
          { refId: 'B', datasource: { type: 'testdata', uid: 'td-1' } },
        ],
      });
    });

    it('does not share nested objects between the original and the copy', () => {
      const original = {
        refId: 'A',
        datasource: { type: 'testdata', uid: 'td-1' },
        sim: { key: { type: 'flight', tick: 10 }, config: { values: [1, 1, 2] } },
      };
      mockQueryRunnerState.queries = [original];

      dataPane.duplicateQuery('A');

      const [[{ queries }]] = jest.mocked(mockQueryRunner.setState).mock.calls;
      const copy = queries![1] as typeof original;
      copy.sim.config.values.push(3);
      copy.sim.key.tick = 20;
      copy.datasource.uid = 'td-2';

      expect(original).toEqual({
        refId: 'A',
        datasource: { type: 'testdata', uid: 'td-1' },
        sim: { key: { type: 'flight', tick: 10 }, config: { values: [1, 1, 2] } },
      });
    });
  });

  describe('bulk query operations', () => {
    it('bulkDeleteQueries removes all specified queries', () => {
      mockQueryRunnerState.queries = [
        { refId: 'A', datasource: { type: 'prometheus', uid: 'prom-1' } },
        { refId: 'B', datasource: { type: 'prometheus', uid: 'prom-1' } },
        { refId: 'C', datasource: { type: 'prometheus', uid: 'prom-1' } },
      ];

      dataPane.bulkDeleteQueries(['A', 'C']);

      expect(mockQueryRunner.setState).toHaveBeenCalledWith(
        expect.objectContaining({
          queries: [{ refId: 'B', datasource: { type: 'prometheus', uid: 'prom-1' } }],
        })
      );
      expect(mockQueryRunner.runQueries).toHaveBeenCalled();
    });

    it('bulkDeleteQueries marks the runner ready when all queries are removed', () => {
      mockQueryRunnerState.queries = [{ refId: 'A', datasource: { type: 'prometheus', uid: 'prom-1' } }];

      dataPane.bulkDeleteQueries(['A']);

      expect(mockQueryRunner.cancelQuery).toHaveBeenCalledTimes(1);
      expect(mockQueryRunner.setState).toHaveBeenCalledWith({
        queries: [],
        _hasFetchedData: true,
        data: expect.objectContaining({ series: [], state: LoadingState.Done }),
      });
      expect(mockQueryRunner.runQueries).not.toHaveBeenCalled();
    });

    it('deleteQuery does not run queries after removing the final query', () => {
      mockQueryRunnerState.queries = [{ refId: 'A', datasource: { type: 'prometheus', uid: 'prom-1' } }];

      dataPane.deleteQuery('A');

      expect(mockQueryRunner.cancelQuery).toHaveBeenCalledTimes(1);
      expect(mockQueryRunner.setState).toHaveBeenCalledWith({
        queries: [],
        _hasFetchedData: true,
        data: expect.objectContaining({ series: [], state: LoadingState.Done }),
      });
      expect(mockQueryRunner.runQueries).not.toHaveBeenCalled();
    });

    it('bulkToggleQueriesHide hides the specified queries', () => {
      mockQueryRunnerState.queries = [
        { refId: 'A', datasource: { type: 'prometheus', uid: 'prom-1' } },
        { refId: 'B', datasource: { type: 'prometheus', uid: 'prom-1' } },
        { refId: 'C', datasource: { type: 'prometheus', uid: 'prom-1' } },
      ];

      dataPane.bulkToggleQueriesHide(['A', 'B'], true);

      expect(mockQueryRunner.setState).toHaveBeenCalledWith({
        queries: [
          { refId: 'A', datasource: { type: 'prometheus', uid: 'prom-1' }, hide: true },
          { refId: 'B', datasource: { type: 'prometheus', uid: 'prom-1' }, hide: true },
          { refId: 'C', datasource: { type: 'prometheus', uid: 'prom-1' } },
        ],
      });
      expect(mockQueryRunner.runQueries).toHaveBeenCalled();
    });

    it('bulkToggleQueriesHide shows hidden queries', () => {
      mockQueryRunnerState.queries = [
        { refId: 'A', datasource: { type: 'prometheus', uid: 'prom-1' }, hide: true },
        { refId: 'B', datasource: { type: 'prometheus', uid: 'prom-1' }, hide: true },
      ];

      dataPane.bulkToggleQueriesHide(['A', 'B'], false);

      expect(mockQueryRunner.setState).toHaveBeenCalledWith({
        queries: [
          { refId: 'A', datasource: { type: 'prometheus', uid: 'prom-1' }, hide: false },
          { refId: 'B', datasource: { type: 'prometheus', uid: 'prom-1' }, hide: false },
        ],
      });
      expect(mockQueryRunner.runQueries).toHaveBeenCalled();
    });
  });

  describe('bulkChangeDataSource', () => {
    const promSettings: DataSourceInstanceSettings = {
      uid: 'prom-uid',
      type: 'prometheus',
      name: 'Prometheus',
      access: 'proxy',
      meta: {
        id: 'prometheus',
        name: 'Prometheus',
        type: 'datasource' as DataSourceInstanceSettings['meta']['type'],
        info: {
          author: { name: '' },
          description: '',
          links: [],
          logos: { small: '', large: '' },
          screenshots: [],
          updated: '',
          version: '',
        },
        module: '',
        baseUrl: '',
      },
      readOnly: false,
      jsonData: {},
    };

    const lokiSettings: DataSourceInstanceSettings = {
      ...promSettings,
      uid: 'loki-uid',
      name: 'Loki',
      type: 'loki',
      meta: { ...promSettings.meta, id: 'loki', name: 'Loki' },
    };

    const promInstance2Settings: DataSourceInstanceSettings = {
      ...promSettings,
      uid: 'prom-uid-2',
      name: 'Prometheus 2',
    };

    let testDataPane: PanelDataPaneNext;

    beforeEach(() => {
      mockGetDataSourceInstance.mockReset();
      mockGetInstanceSettings.mockReset();
      mockGetDataSourceInstance.mockResolvedValue({});

      testDataPane = new PanelDataPaneNext({
        panelRef: { resolve: () => mockPanel } as SceneObjectRef<VizPanel>,
      });
    });

    it('switches all selected queries to the new datasource (single-datasource panel)', async () => {
      mockQueryRunnerState.datasource = { uid: 'prom-uid', type: 'prometheus' };
      mockQueryRunnerState.queries = [
        { refId: 'A', datasource: { uid: 'prom-uid', type: 'prometheus' } },
        { refId: 'B', datasource: { uid: 'prom-uid', type: 'prometheus' } },
        { refId: 'C', datasource: { uid: 'prom-uid', type: 'prometheus' } },
      ];

      mockGetInstanceSettings.mockReturnValue(promInstance2Settings);

      await testDataPane.bulkChangeDataSource(['A', 'B'], { uid: 'prom-uid-2', type: 'prometheus' });

      // Same type — no getDefaultQuery call, just datasource ref update
      const queriesCall = (mockQueryRunner.setState as jest.Mock).mock.calls.find(([args]) => args.queries);
      expect(queriesCall).toBeDefined();
      const { queries } = queriesCall![0];

      expect(queries.find((q: DataQuery) => q.refId === 'A').datasource?.uid).toBe('prom-uid-2');
      expect(queries.find((q: DataQuery) => q.refId === 'B').datasource?.uid).toBe('prom-uid-2');
      // C was not in the selection — must be unchanged
      expect(queries.find((q: DataQuery) => q.refId === 'C').datasource?.uid).toBe('prom-uid');
    });

    it('only switches the selected queries without touching unselected ones (mixed-datasource panel)', async () => {
      // Panel is already Mixed; only selected queries should change
      mockQueryRunnerState.datasource = { uid: '-- Mixed --', type: 'mixed' };
      mockQueryRunnerState.queries = [
        { refId: 'A', datasource: { uid: 'prom-uid', type: 'prometheus' } },
        { refId: 'B', datasource: { uid: 'loki-uid', type: 'loki' } },
        { refId: 'C', datasource: { uid: 'prom-uid', type: 'prometheus' } },
      ];

      mockGetInstanceSettings.mockReturnValue(promInstance2Settings);

      await testDataPane.bulkChangeDataSource(['A', 'C'], { uid: 'prom-uid-2', type: 'prometheus' });

      const queriesCall = (mockQueryRunner.setState as jest.Mock).mock.calls.find(([args]) => args.queries);
      expect(queriesCall).toBeDefined();
      const { queries } = queriesCall![0];

      expect(queries.find((q: DataQuery) => q.refId === 'A').datasource?.uid).toBe('prom-uid-2');
      // B was not selected — stays on loki
      expect(queries.find((q: DataQuery) => q.refId === 'B').datasource?.uid).toBe('loki-uid');
      expect(queries.find((q: DataQuery) => q.refId === 'C').datasource?.uid).toBe('prom-uid-2');
    });

    it('applies getDefaultQuery template when switching to a different datasource type', async () => {
      mockQueryRunnerState.datasource = { uid: 'prom-uid', type: 'prometheus' };
      mockQueryRunnerState.queries = [
        { refId: 'A', datasource: { uid: 'prom-uid', type: 'prometheus' }, expr: 'rate(requests[5m])' },
        { refId: 'B', datasource: { uid: 'prom-uid', type: 'prometheus' }, expr: 'rate(errors[5m])' },
      ];

      const lokiApi = { getDefaultQuery: jest.fn().mockReturnValue({ logQL: '', maxLines: 1000 }) };
      mockGetDataSourceInstance.mockResolvedValue(lokiApi);

      mockGetInstanceSettings.mockImplementation((ref: { uid?: string } | string) => {
        const uid = typeof ref === 'string' ? ref : ref?.uid;
        return uid === 'loki-uid' ? lokiSettings : promSettings;
      });

      await testDataPane.bulkChangeDataSource(['A', 'B'], { uid: 'loki-uid', type: 'loki' });

      const queriesCall = (mockQueryRunner.setState as jest.Mock).mock.calls.find(([args]) => args.queries);
      expect(queriesCall).toBeDefined();
      const { queries } = queriesCall![0];

      // Both selected queries should have the new DS and Loki default fields merged in
      const queryA = queries.find((q: DataQuery) => q.refId === 'A');
      const queryB = queries.find((q: DataQuery) => q.refId === 'B');

      expect(queryA.datasource?.uid).toBe('loki-uid');
      expect(queryA.logQL).toBe('');
      expect(queryA.maxLines).toBe(1000);

      expect(queryB.datasource?.uid).toBe('loki-uid');
      expect(queryB.logQL).toBe('');
      expect(queryB.maxLines).toBe(1000);
    });

    it('transitions the panel to Mixed mode when it was not Mixed before', async () => {
      mockQueryRunnerState.datasource = { uid: 'prom-uid', type: 'prometheus' };
      mockQueryRunnerState.queries = [
        { refId: 'A', datasource: { uid: 'prom-uid', type: 'prometheus' } },
        { refId: 'B', datasource: { uid: 'prom-uid', type: 'prometheus' } },
      ];

      mockGetInstanceSettings.mockReturnValue(promInstance2Settings);

      await testDataPane.bulkChangeDataSource(['A'], { uid: 'prom-uid-2', type: 'prometheus' });

      expect(mockQueryRunner.setState).toHaveBeenCalledWith(
        expect.objectContaining({
          datasource: { type: 'mixed', uid: '-- Mixed --' },
        })
      );
    });

    it('does not re-transition when the panel is already Mixed', async () => {
      mockQueryRunnerState.datasource = { uid: '-- Mixed --', type: 'mixed' };
      mockQueryRunnerState.queries = [
        { refId: 'A', datasource: { uid: 'prom-uid', type: 'prometheus' } },
        { refId: 'B', datasource: { uid: 'loki-uid', type: 'loki' } },
      ];

      mockGetInstanceSettings.mockReturnValue(promInstance2Settings);

      await testDataPane.bulkChangeDataSource(['A'], { uid: 'prom-uid-2', type: 'prometheus' });

      const mixedTransitionCall = (mockQueryRunner.setState as jest.Mock).mock.calls.find(
        ([args]) => args.datasource?.uid === '-- Mixed --'
      );
      expect(mixedTransitionCall).toBeUndefined();
    });

    it('sets dsError and does not update queries when the target datasource is not found', async () => {
      mockQueryRunnerState.datasource = { uid: 'prom-uid', type: 'prometheus' };
      mockQueryRunnerState.queries = [{ refId: 'A', datasource: { uid: 'prom-uid', type: 'prometheus' } }];

      mockGetInstanceSettings.mockReturnValue(undefined); // not found

      await testDataPane.bulkChangeDataSource(['A'], { uid: 'nonexistent', type: 'unknown' });

      expect(testDataPane.state.dsError).toBeInstanceOf(Error);
      expect(testDataPane.state.dsError?.message).toBe('Datasource not found: nonexistent');
      expect(mockQueryRunner.setState).not.toHaveBeenCalled();
    });

    it('sets dsError and does not update queries when get() fails for the target datasource', async () => {
      mockQueryRunnerState.datasource = { uid: 'prom-uid', type: 'prometheus' };
      mockQueryRunnerState.queries = [{ refId: 'A', datasource: { uid: 'prom-uid', type: 'prometheus' } }];

      mockGetInstanceSettings.mockReturnValue({ ...lokiSettings, name: 'Loki & "prod"' });
      mockGetDataSourceInstance.mockRejectedValue(new Error('Plugin not found'));

      await testDataPane.bulkChangeDataSource(['A'], { uid: 'loki-uid', type: 'loki' });

      expect(testDataPane.state.dsError?.message).toBe('Failed to load datasource: Loki & "prod"');
      expect(mockQueryRunner.setState).not.toHaveBeenCalled();
    });

    it('clears dsError after a subsequent successful bulk datasource change', async () => {
      mockQueryRunnerState.datasource = { uid: 'prom-uid', type: 'prometheus' };
      mockQueryRunnerState.queries = [{ refId: 'A', datasource: { uid: 'prom-uid', type: 'prometheus' } }];

      mockGetInstanceSettings.mockReturnValueOnce(undefined);

      await testDataPane.bulkChangeDataSource(['A'], { uid: 'nonexistent', type: 'unknown' });

      expect(testDataPane.state.dsError).toBeInstanceOf(Error);

      mockGetInstanceSettings.mockReturnValue(promInstance2Settings);

      await testDataPane.bulkChangeDataSource(['A'], { uid: 'prom-uid-2', type: 'prometheus' });

      expect(testDataPane.state.dsError).toBeUndefined();
    });

    it('runs queries after a successful datasource change', async () => {
      mockQueryRunnerState.datasource = { uid: 'prom-uid', type: 'prometheus' };
      mockQueryRunnerState.queries = [{ refId: 'A', datasource: { uid: 'prom-uid', type: 'prometheus' } }];

      mockGetInstanceSettings.mockReturnValue(promInstance2Settings);

      await testDataPane.bulkChangeDataSource(['A'], { uid: 'prom-uid-2', type: 'prometheus' });

      expect(mockQueryRunner.runQueries).toHaveBeenCalled();
    });
  });

  describe('bulk transformation operations', () => {
    const mockTransformations: DataTransformerConfig[] = [
      { id: 'organize', options: {} },
      { id: 'reduce', options: {} },
      { id: 'filter', options: {} },
    ];

    let mockTransformer: SceneDataTransformer;

    beforeEach(() => {
      mockTransformer = new SceneDataTransformer({
        transformations: mockTransformations,
        $data: mockQueryRunner,
      });

      jest.spyOn(mockTransformer, 'setState');
      mockPanel.state.$data = mockTransformer;
    });

    it('bulkDeleteTransformations removes specified transformations by index', () => {
      dataPane.bulkDeleteTransformations([0, 2]);

      expect(mockTransformer.setState).toHaveBeenCalledWith({
        transformations: [{ id: 'reduce', options: {} }],
      });
      expect(mockQueryRunner.runQueries).toHaveBeenCalled();
    });

    it('bulkToggleTransformationsDisabled disables specified transformations', () => {
      dataPane.bulkToggleTransformationsDisabled([0, 1], true);

      expect(mockTransformer.setState).toHaveBeenCalledWith({
        transformations: [
          { id: 'organize', options: {}, disabled: true },
          { id: 'reduce', options: {}, disabled: true },
          { id: 'filter', options: {} },
        ],
      });
      expect(mockQueryRunner.runQueries).toHaveBeenCalled();
    });

    it('bulkToggleTransformationsDisabled leaves a transformation with a static refId in place', () => {
      const named: DataTransformerConfig = { id: 'reduce', refId: 'T-A', options: {} };
      const namedTransformer = new SceneDataTransformer({
        transformations: [named, { id: 'groupBy', options: {} }],
        $data: mockQueryRunner,
      });
      jest.spyOn(namedTransformer, 'setState');
      mockPanel.state.$data = namedTransformer;

      dataPane.bulkToggleTransformationsDisabled([1], true);

      expect(namedTransformer.setState).toHaveBeenCalledWith({
        transformations: [named, { id: 'groupBy', options: {}, disabled: true }],
      });
    });
  });
});
