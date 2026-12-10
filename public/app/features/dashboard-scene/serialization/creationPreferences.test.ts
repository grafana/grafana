import { HttpResponse, http } from 'msw';

import { config, setBackendSrv } from '@grafana/runtime';
import { FlagKeys } from '@grafana/runtime/internal';
import { defaultDashboard, DashboardCursorSync as DashboardCursorSyncV1 } from '@grafana/schema';
import { defaultSpec } from '@grafana/schema/apis/dashboard.grafana.app/v2';
import { DASHBOARD_PREFERENCES_MERGED_URL } from '@grafana/test-utils/handlers';
import server, { setupMockServer } from '@grafana/test-utils/server';
import { getFolderFixtures, setMockDashboardPreferences, setTestFlags } from '@grafana/test-utils/unstable';
import { backendSrv } from 'app/core/services/backend_srv';
import { configureStore } from 'app/store/configureStore';
import { type DashboardDataDTO } from 'app/types/dashboard';

import {
  applyCreationPreferencesV1,
  applyCreationPreferencesV2,
  fetchCreationPreferences,
  toCreationPreferences,
} from './creationPreferences';

setBackendSrv(backendSrv);
setupMockServer();

const newV1Dashboard = (): DashboardDataDTO => ({ ...defaultDashboard, title: 'New dashboard', uid: '' });

describe('toCreationPreferences', () => {
  const originalMinRefreshInterval = config.minRefreshInterval;
  afterEach(() => {
    config.minRefreshInterval = originalMinRefreshInterval;
  });

  it('keeps every valid value', () => {
    expect(
      toCreationPreferences({
        preload: false,
        autoRefresh: '5m',
        autoRefreshIntervals: ['1m', '5m'],
        timeRange: { from: 'now-7d', to: 'now' },
        cursorSync: 'Tooltip',
      })
    ).toEqual({
      preload: false,
      autoRefresh: '5m',
      autoRefreshIntervals: ['1m', '5m'],
      timeRange: { from: 'now-7d', to: 'now' },
      cursorSync: 'Tooltip',
    });
  });

  it.each([
    { desc: 'an auto refresh that is not a duration', defaults: { autoRefresh: 'often' } },
    { desc: 'a time range that is not a date', defaults: { timeRange: { from: 'last tuesday', to: 'now' } } },
    { desc: 'an unknown cursor sync', defaults: { cursorSync: 'Sideways' } },
    { desc: 'refresh intervals that are all invalid', defaults: { autoRefreshIntervals: ['soon'] } },
  ])('drops $desc', ({ defaults }) => {
    expect(toCreationPreferences(defaults)).toEqual({});
  });

  it('raises a refresh below the minimum to the shortest allowed interval and drops shorter intervals', () => {
    config.minRefreshInterval = '1m';

    expect(toCreationPreferences({ autoRefresh: '10s', autoRefreshIntervals: ['10s', '1m', '5m'] })).toEqual({
      autoRefresh: '1m',
      autoRefreshIntervals: ['1m', '5m'],
    });
  });

  it.each([
    { desc: 'the default intervals', defaults: { autoRefresh: '7m' }, autoRefresh: '5m' },
    {
      desc: 'intervals from another tier',
      defaults: { autoRefresh: '7m', autoRefreshIntervals: ['5m', '1m', '1h'] },
      autoRefresh: '5m',
    },
    {
      desc: 'intervals that are all longer',
      defaults: { autoRefresh: '5m', autoRefreshIntervals: ['1h', '10m'] },
      autoRefresh: '10m',
    },
  ])('rounds a refresh that is not one of $desc to one that is', ({ defaults, autoRefresh }) => {
    expect(toCreationPreferences(defaults).autoRefresh).toBe(autoRefresh);
  });

  it('rounds a refresh raised past the minimum to a default interval above it', () => {
    config.minRefreshInterval = '2m';

    expect(toCreationPreferences({ autoRefresh: '10s' })).toEqual({ autoRefresh: '5m' });
  });

  it('keeps an auto refresh of auto, which the minimum never raises', () => {
    config.minRefreshInterval = '1m';

    expect(toCreationPreferences({ autoRefresh: 'auto' })).toEqual({ autoRefresh: 'auto' });
  });

  it('keeps an empty auto refresh, which turns auto refresh off', () => {
    config.minRefreshInterval = '1m';

    expect(toCreationPreferences({ autoRefresh: '' })).toEqual({ autoRefresh: '' });
  });
});

describe('applyCreationPreferencesV1', () => {
  it('writes each preference to its v1 save model field', () => {
    const dashboard = newV1Dashboard();

    applyCreationPreferencesV1(dashboard, {
      preload: true,
      autoRefresh: '30s',
      autoRefreshIntervals: ['30s', '1m'],
      timeRange: { from: 'now-1h', to: 'now' },
      cursorSync: 'Crosshair',
    });

    expect(dashboard).toMatchObject({
      preload: true,
      refresh: '30s',
      timepicker: { refresh_intervals: ['30s', '1m'] },
      time: { from: 'now-1h', to: 'now' },
      graphTooltip: 1,
    });
  });

  it.each([
    { cursorSync: 'Off' as const, graphTooltip: DashboardCursorSyncV1.Off },
    { cursorSync: 'Crosshair' as const, graphTooltip: DashboardCursorSyncV1.Crosshair },
    { cursorSync: 'Tooltip' as const, graphTooltip: DashboardCursorSyncV1.Tooltip },
  ])('maps cursor sync $cursorSync to graphTooltip $graphTooltip', ({ cursorSync, graphTooltip }) => {
    const dashboard = newV1Dashboard();

    applyCreationPreferencesV1(dashboard, { cursorSync });

    expect(dashboard.graphTooltip).toBe(graphTooltip);
  });

  it('leaves the dashboard unchanged when no tier sets anything', () => {
    const dashboard = newV1Dashboard();

    applyCreationPreferencesV1(dashboard, {});

    expect(dashboard).toEqual(newV1Dashboard());
  });
});

describe('applyCreationPreferencesV2', () => {
  it('writes each preference to its v2 spec field', () => {
    const spec = defaultSpec();

    applyCreationPreferencesV2(spec, {
      preload: true,
      autoRefresh: '30s',
      autoRefreshIntervals: ['30s', '1m'],
      timeRange: { from: 'now-1h', to: 'now' },
      cursorSync: 'Tooltip',
    });

    expect(spec).toMatchObject({
      preload: true,
      cursorSync: 'Tooltip',
      timeSettings: { autoRefresh: '30s', autoRefreshIntervals: ['30s', '1m'], from: 'now-1h', to: 'now' },
    });
  });

  it('leaves the spec unchanged when no tier sets anything', () => {
    const spec = defaultSpec();

    applyCreationPreferencesV2(spec, {});

    expect(spec).toEqual(defaultSpec());
  });
});

describe('fetchCreationPreferences', () => {
  const [, { folderA, folderA_folderB }] = getFolderFixtures();
  const mergedRequests: URL[] = [];
  const logMergedRequest = ({ request }: { request: Request }) => {
    const url = new URL(request.url);
    if (url.pathname.endsWith('/dashboardpreferences/merged')) {
      mergedRequests.push(url);
    }
  };

  beforeAll(() => {
    configureStore();
  });

  beforeEach(() => {
    mergedRequests.length = 0;
    server.events.on('request:start', logMergedRequest);
    setTestFlags({ [FlagKeys.GrafanaDashboardPreferences]: true });
  });

  afterEach(() => {
    server.events.removeListener('request:start', logMergedRequest);
    setTestFlags({});
  });

  it('returns the preferences of the folder, inherited from its parent', async () => {
    setMockDashboardPreferences('namespace', { dashboard: { preload: true } });
    setMockDashboardPreferences(`folder-${folderA.item.uid}`, { dashboard: { cursorSync: 'Crosshair' } });

    expect(await fetchCreationPreferences(folderA_folderB.item.uid)).toEqual({
      preload: true,
      cursorSync: 'Crosshair',
    });
    expect(mergedRequests.map((url) => url.searchParams.get('folder'))).toEqual([folderA_folderB.item.uid]);
  });

  it.each([
    { desc: 'no folder', folderUid: undefined },
    { desc: 'the general folder', folderUid: 'general' },
  ])('sends no folder for $desc', async ({ folderUid }) => {
    setMockDashboardPreferences('namespace', { dashboard: { autoRefresh: '5m' } });

    expect(await fetchCreationPreferences(folderUid)).toEqual({ autoRefresh: '5m' });
    expect(mergedRequests).toHaveLength(1);
    expect(mergedRequests[0].searchParams.has('folder')).toBe(false);
  });

  it('refetches on every call, so a tier changed since the last new dashboard applies', async () => {
    setMockDashboardPreferences('namespace', { dashboard: { autoRefresh: '5m' } });
    await fetchCreationPreferences();
    setMockDashboardPreferences('namespace', { dashboard: { autoRefresh: '15m' } });

    expect(await fetchCreationPreferences()).toEqual({ autoRefresh: '15m' });
    expect(mergedRequests).toHaveLength(2);
  });

  it('returns no preferences instead of throwing when the request fails', async () => {
    const warn = jest.spyOn(console, 'warn').mockImplementation(() => {});
    server.use(http.get(DASHBOARD_PREFERENCES_MERGED_URL, () => HttpResponse.json({}, { status: 500 })));

    await expect(fetchCreationPreferences(folderA.item.uid)).resolves.toEqual({});
    expect(warn).toHaveBeenCalledTimes(1);
    expect(mergedRequests).toHaveLength(1);
    warn.mockRestore();
  });

  it('falls back to the top level when the folder is gone', async () => {
    setMockDashboardPreferences('namespace', { dashboard: { autoRefresh: '5m' } });

    expect(await fetchCreationPreferences('deleted-folder')).toEqual({ autoRefresh: '5m' });
    expect(mergedRequests.map((url) => url.searchParams.get('folder'))).toEqual(['deleted-folder', null]);
  });

  it('falls back to the top level when the user cannot read the folder', async () => {
    setMockDashboardPreferences('namespace', { dashboard: { autoRefresh: '5m' } });
    server.use(
      http.get(DASHBOARD_PREFERENCES_MERGED_URL, ({ request }) =>
        new URL(request.url).searchParams.has('folder') ? HttpResponse.json({}, { status: 403 }) : undefined
      )
    );

    expect(await fetchCreationPreferences(folderA.item.uid)).toEqual({ autoRefresh: '5m' });
    expect(mergedRequests).toHaveLength(2);
  });

  it('sends no request while the feature flag is off', async () => {
    setTestFlags({ [FlagKeys.GrafanaDashboardPreferences]: false });
    setMockDashboardPreferences('namespace', { dashboard: { preload: true } });

    expect(await fetchCreationPreferences()).toEqual({});
    expect(mergedRequests).toHaveLength(0);
  });
});
