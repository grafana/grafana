import { type DataSourceApi, PluginType, VariableSupportType } from '@grafana/data';
import { config, setBackendSrv } from '@grafana/runtime';
import { FlagKeys } from '@grafana/runtime/internal';
import server, { setupMockServer } from '@grafana/test-utils/server';
import { getFolderFixtures, setMockDashboardPreferences, setTestFlags } from '@grafana/test-utils/unstable';
import { backendSrv } from 'app/core/services/backend_srv';
import { configureStore } from 'app/store/configureStore';

import { buildNewDashboardSaveModel, buildNewDashboardSaveModelV2 } from './buildNewDashboardSaveModel';

const fakeDsMock: DataSourceApi = {
  name: 'fake-std',
  type: 'fake-std',
  getRef: () => ({ type: 'fake-std', uid: 'fake-std' }),
  query: () =>
    Promise.resolve({
      data: [],
    }),
  testDatasource: () => Promise.resolve({ status: 'success', message: 'abc' }),
  meta: {
    id: 'fake-std',
    type: PluginType.datasource,
    module: 'fake-std',
    baseUrl: '',
    name: 'fake-std',
    info: {
      author: { name: '' },
      description: '',
      links: [],
      logos: { large: '', small: '' },
      updated: '',
      version: '',
      screenshots: [],
    },
  },
  // Standard variable support
  variables: {
    getType: () => VariableSupportType.Standard,
    toDataQuery: (q) => ({ ...q, refId: 'FakeDataSource-refId' }),
  },
  getTagKeys: jest.fn(),
  getGroupByKeys: jest.fn(),
  uid: 'fake-std',
};

jest.mock('@grafana/runtime', () => ({
  ...jest.requireActual('@grafana/runtime'),
  config: {
    theme2: jest.requireActual('@grafana/data').createTheme(),
    featureToggles: {},
    apps: {},
    bootData: {
      ...jest.requireActual('@grafana/runtime').config.bootData,
      user: {
        timezone: 'Africa/Abidjan',
      },
    },
  },
  getDataSourceInstance: (): Promise<DataSourceApi> => Promise.resolve(fakeDsMock),
}));

describe('buildNewDashboardSaveModelV1', () => {
  it('should not have template variables defined by default', async () => {
    const result = await buildNewDashboardSaveModel();
    expect(result.dashboard.templating).toBeUndefined();
  });

  describe('preload', () => {
    const originalDefault = config.dashboardDefaultPreload;
    afterEach(() => {
      config.dashboardDefaultPreload = originalDefault;
    });

    it('seeds preload from the instance default', async () => {
      config.dashboardDefaultPreload = true;
      expect((await buildNewDashboardSaveModel()).dashboard.preload).toBe(true);

      config.dashboardDefaultPreload = false;
      expect((await buildNewDashboardSaveModel()).dashboard.preload).toBe(false);
    });
  });

  describe('when the newDashboardWithFiltersAndGroupBy flag is on', () => {
    beforeAll(() => {
      setTestFlags({ newDashboardWithFiltersAndGroupBy: true });
    });
    afterAll(() => {
      setTestFlags({});
    });

    it('should add filter and group by variables if the datasource supports it and is set as default', async () => {
      const result = await buildNewDashboardSaveModel();
      expect(result.dashboard.templating?.list).toHaveLength(2);
      expect(result.dashboard.templating?.list?.[0].type).toBe('adhoc');
      expect(result.dashboard.templating?.list?.[1].type).toBe('groupby');
    });

    it("should set the new dashboard's timezone to the user's timezone", async () => {
      const result = await buildNewDashboardSaveModel();
      expect(result.dashboard.timezone).toEqual('Africa/Abidjan');
    });
  });
});

describe('buildNewDashboardSaveModelV2', () => {
  beforeEach(() => {
    setTestFlags({ 'grafana.dashboardAutoGridDefault': false });
  });

  afterAll(() => {
    setTestFlags({});
  });

  it('should not have template variables defined by default', async () => {
    const result = await buildNewDashboardSaveModelV2();
    expect(result.spec.variables).toEqual([]);
  });

  describe('preload', () => {
    const originalDefault = config.dashboardDefaultPreload;
    afterEach(() => {
      config.dashboardDefaultPreload = originalDefault;
    });

    // The v2 schema default is a hardcoded false, so this has to win over the spread.
    it('seeds preload from the instance default', async () => {
      config.dashboardDefaultPreload = true;
      expect((await buildNewDashboardSaveModelV2()).spec.preload).toBe(true);

      config.dashboardDefaultPreload = false;
      expect((await buildNewDashboardSaveModelV2()).spec.preload).toBe(false);
    });
  });

  it('should use custom grid for the dashboard and its default layout when the feature toggle is disabled', async () => {
    const result = await buildNewDashboardSaveModelV2();

    expect(result.spec.layout.kind).toBe('GridLayout');
    expect(result.spec.preferences?.layout?.kind).toBe('GridLayout');
  });

  it('should use auto grid for the dashboard and its default layout when the feature toggle is enabled', async () => {
    setTestFlags({ 'grafana.dashboardAutoGridDefault': true });

    const result = await buildNewDashboardSaveModelV2();

    expect(result.spec.layout.kind).toBe('AutoGridLayout');
    expect(result.spec.preferences?.layout?.kind).toBe('AutoGridLayout');
  });

  describe('when the newDashboardWithFiltersAndGroupBy flag is on', () => {
    // setTestFlags replaces the whole flag set, so re-apply the outer beforeEach's flag alongside this one.
    beforeEach(() => {
      setTestFlags({ 'grafana.dashboardAutoGridDefault': false, newDashboardWithFiltersAndGroupBy: true });
    });

    it('should add filter and group by variables if the datasource supports it and is set as default', async () => {
      const result = await buildNewDashboardSaveModelV2();
      expect(result.spec.variables).toHaveLength(2);
      expect(result.spec.variables[0].kind).toBe('AdhocVariable');
      expect(result.spec.variables[1].kind).toBe('GroupByVariable');
    });

    it("should set the new dashboard's timezone to the user's timezone", async () => {
      const result = await buildNewDashboardSaveModelV2();
      expect(result.spec.timeSettings.timezone).toEqual('Africa/Abidjan');
    });
  });
});

describe('seeding new dashboards from dashboard preferences', () => {
  const [, { folderA }] = getFolderFixtures();
  const originalDefault = config.dashboardDefaultPreload;

  setBackendSrv(backendSrv);
  setupMockServer();

  beforeAll(() => {
    configureStore();
  });

  beforeEach(() => {
    setTestFlags({ [FlagKeys.GrafanaDashboardPreferences]: true });
    config.dashboardDefaultPreload = true;
    setMockDashboardPreferences('namespace', {
      dashboard: { preload: false, autoRefresh: '5m', timeRange: { from: 'now-24h', to: 'now' } },
    });
    setMockDashboardPreferences(`folder-${folderA.item.uid}`, { dashboard: { cursorSync: 'Tooltip' } });
  });

  afterEach(() => {
    setTestFlags({});
    config.dashboardDefaultPreload = originalDefault;
  });

  const preferenceRequests = () => {
    const urls: string[] = [];
    server.events.on('request:start', ({ request }) => {
      if (request.url.includes('dashboardpreferences')) {
        urls.push(request.url);
      }
    });
    return urls;
  };

  afterEach(() => {
    server.events.removeAllListeners();
  });

  it('seeds from the folder in the URL, with tier values beating the instance preload default', async () => {
    const { spec } = await buildNewDashboardSaveModelV2(folderA.item.uid, { seedPreferences: true });

    expect(spec.preload).toBe(false);
    expect(spec.cursorSync).toBe('Tooltip');
    expect(spec.timeSettings).toMatchObject({ autoRefresh: '5m', from: 'now-24h', to: 'now' });
  });

  it('does not seed or send a request unless asked to', async () => {
    const requests = preferenceRequests();

    const { spec } = await buildNewDashboardSaveModelV2(folderA.item.uid);

    expect(spec.preload).toBe(true);
    expect(spec.cursorSync).toBe('Off');
    expect(spec.timeSettings).toMatchObject({ autoRefresh: '', from: 'now-6h', to: 'now' });
    expect(requests).toEqual([]);
  });

  it('builds the same dashboard as without seeding, and sends no request, while the flag is off', async () => {
    setTestFlags({ [FlagKeys.GrafanaDashboardPreferences]: false });
    const requests = preferenceRequests();

    const seeded = await buildNewDashboardSaveModelV2(folderA.item.uid, { seedPreferences: true });

    // Only the spec, since metadata has a creation timestamp.
    expect(seeded.spec).toEqual((await buildNewDashboardSaveModelV2(folderA.item.uid)).spec);
    expect(requests).toEqual([]);
  });

  it('seeds only the org tier when the URL has no folder', async () => {
    const { spec } = await buildNewDashboardSaveModelV2(undefined, { seedPreferences: true });

    expect(spec.timeSettings.autoRefresh).toBe('5m');
    expect(spec.cursorSync).toBe('Off');
  });
});
