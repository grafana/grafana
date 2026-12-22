import { http, HttpResponse } from 'msw';
import { makeDataSourceSettings } from 'test/helpers/makeDataSourceSettings';
import { testWithAppKind } from 'test/helpers/testWithAppKind';
import { NOTEBOOK_KIND, testWithNotebooks } from 'test/helpers/testWithNotebooks';
import { testWithStarsUser } from 'test/helpers/testWithStarsUser';
import { render, screen, waitFor, within } from 'test/test-utils';

import { type DashboardHit } from '@grafana/api-clients/rtkq/dashboard/v0alpha1';
import { config, reportInteraction, setBackendSrv } from '@grafana/runtime';
import { setDataSourceInstanceSettings } from '@grafana/runtime/internal';
import { mockComboboxRect } from '@grafana/test-utils';
import {
  getAppKindHandlers,
  getCustomSearchHandler,
  getKindSearchHandler,
  searchRoute,
} from '@grafana/test-utils/handlers';
import server, { setupMockServer } from '@grafana/test-utils/server';
import {
  MOCK_APP_KIND,
  setMockStarred,
  setMockStarredDashboards,
  setMockStarredFolders,
} from '@grafana/test-utils/unstable';
import { interceptLinkClicks } from 'app/core/navigation/patch/interceptLinkClicks';
import { backendSrv } from 'app/core/services/backend_srv';
import { contextSrv } from 'app/core/services/context_srv';
import { pageHistorySrv } from 'app/core/services/pageHistory/pageHistorySrv';
import { type PageHistoryEntry } from 'app/core/services/pageHistory/types';
import { AccessControlAction } from 'app/types/accessControl';

import {
  clearHistoryClicked,
  ctaClicked,
  recentActivityFilterChanged,
  recentActivityShown,
  tabChanged,
} from '../analytics/main';

import { DashboardTabs } from './DashboardTabs';

jest.mock('@grafana/runtime', () => ({
  ...jest.requireActual('@grafana/runtime'),
  reportInteraction: jest.fn(),
}));
jest.mock('../analytics/main', () => ({
  ctaClicked: jest.fn(),
  tabChanged: jest.fn(),
  clearHistoryClicked: jest.fn(),
  recentActivityShown: jest.fn(),
  recentActivityFilterChanged: jest.fn(),
}));
jest.mock('app/core/services/pageHistory/pageHistorySrv', () => ({
  pageHistorySrv: { getEntries: jest.fn(), clear: jest.fn() },
}));

setBackendSrv(backendSrv);
setupMockServer();
// The kind filter is a Combobox; without a measured rect the virtualizer renders no options in jsdom.
mockComboboxRect();

const FILTER_KEY = 'grafana.home.recentActivity.filter';

function makeDashboardHit(overrides: Partial<DashboardHit> & { name: string; title: string }): DashboardHit {
  return {
    resource: 'dashboards',
    folder: 'general',
    field: {},
    ...overrides,
  };
}

const recentHits: DashboardHit[] = [
  makeDashboardHit({ name: 'recent-1', title: 'Recent Dashboard 1' }),
  makeDashboardHit({ name: 'recent-2', title: 'Recent Dashboard 2' }),
];

const starredHits: DashboardHit[] = [
  makeDashboardHit({ name: 'starred-1', title: 'Starred Dashboard 1' }),
  makeDashboardHit({ name: 'starred-2', title: 'Starred Dashboard 2' }),
  makeDashboardHit({ name: 'starred-3', title: 'Starred Dashboard 3' }),
];

const mostUsedHits: DashboardHit[] = [
  makeDashboardHit({ name: 'most-used-1', title: 'Most Used Dashboard 1', field: { views_last_30_days: 100 } }),
  makeDashboardHit({ name: 'most-used-2', title: 'Most Used Dashboard 2', field: { views_last_30_days: 50 } }),
  makeDashboardHit({ name: 'most-used-3', title: 'Most Used Dashboard 3', field: { views_last_30_days: null } }),
];

function dashboardEntry(uid: string, search = ''): PageHistoryEntry {
  return { kind: 'dashboard', uid, pathname: `/d/${uid}/x`, search, lastVisited: Date.now() - 60_000 };
}

/** The page history, newest first. */
function seedHistory(entries: PageHistoryEntry[]) {
  jest.mocked(pageHistorySrv.getEntries).mockResolvedValue(entries);
}

/** Visited dashboards in page history, newest first. */
function seedRecent(uids: string[]) {
  seedHistory(uids.map((uid) => dashboardEntry(uid)));
}

testWithStarsUser();
testWithAppKind();

beforeEach(() => {
  jest.clearAllMocks();
  window.localStorage.removeItem(FILTER_KEY);
  setMockStarredDashboards([]);
  config.licenseInfo.enabledFeatures = {};
  // Every tab searches by the uids it owns (history, stars, views), so one handler serves them all.
  server.use(getCustomSearchHandler([...recentHits, ...starredHits, ...mostUsedHits]));
  // restoreAllMocks wipes the implementation, so the empty default must come back every test.
  seedHistory([]);
  jest.mocked(pageHistorySrv.clear).mockResolvedValue();
});

afterEach(() => {
  jest.restoreAllMocks();
});

describe('DashboardTabs', () => {
  it('shows a loading skeleton until the initial fetches settle, then the tab bar', async () => {
    seedRecent(['recent-1', 'recent-2']);

    render(<DashboardTabs />);

    // tab bar is hidden behind the skeleton until data lands
    expect(screen.getByTestId('home-tabbed-card-skeleton')).toBeInTheDocument();
    expect(screen.queryByRole('tab')).not.toBeInTheDocument();

    expect(await screen.findByRole('tab', { name: /recent/i, selected: true })).toBeInTheDocument();
    expect(screen.queryByTestId('home-tabbed-card-skeleton')).not.toBeInTheDocument();
  });

  it('lands directly on Starred when Recent is empty, without flashing the Recent tab', async () => {
    // no recent activity; starred has items (analytics off by default → no most-used tab)
    setMockStarredDashboards(['starred-1', 'starred-2', 'starred-3']);

    render(<DashboardTabs />);

    // the first tab bar shown is already on Starred — no Recent→Starred flip
    expect(await screen.findByRole('tab', { name: /starred/i, selected: true })).toBeInTheDocument();
    expect(screen.getByRole('tab', { name: /recent/i })).toHaveAttribute('aria-selected', 'false');
    expect(jest.mocked(tabChanged)).not.toHaveBeenCalled();
  });

  it('switches to Starred tab and shows starred dashboards', async () => {
    seedRecent(['recent-1']);
    setMockStarredDashboards(['starred-1', 'starred-2', 'starred-3']);

    const { user } = render(<DashboardTabs />);

    await user.click(await screen.findByRole('tab', { name: /starred/i }));

    expect(screen.getByRole('tab', { name: /starred/i })).toHaveAttribute('aria-selected', 'true');

    expect(await screen.findByText('Starred Dashboard 1')).toBeInTheDocument();
    expect(screen.getByText('Starred Dashboard 2')).toBeInTheDocument();
    expect(screen.getByText('Starred Dashboard 3')).toBeInTheDocument();
  });

  it('lists a starred object of an app kind among the starred dashboards, under its kind and linking into the plugin', async () => {
    setMockStarredDashboards(['starred-1']);
    setMockStarred(MOCK_APP_KIND.group, MOCK_APP_KIND.kind, ['t1']);
    server.use(...getAppKindHandlers(MOCK_APP_KIND, [{ name: 't1', title: 'Capacity review' }]));

    render(<DashboardTabs />);

    // Recent is empty, so the card lands on Starred.
    const row = await screen.findByRole('link', { name: /^Capacity review/ });
    expect(row).toHaveAttribute('href', '/a/test-things-app/things/t1');
    // The kind is outside folders, so its list stands where a dashboard's folder would
    expect(within(row).getByText('Things')).toBeInTheDocument();
    // The two searches answer in either order
    expect(await screen.findByText('Starred Dashboard 1')).toBeInTheDocument();
    expect(await screen.findByRole('tab', { name: /starred.*2/i })).toBeInTheDocument();
  });

  describe('with notebooks', () => {
    testWithNotebooks();

    it('shows "Notebooks" under a starred notebook, which has no folder to show', async () => {
      setMockStarred(NOTEBOOK_KIND.group, NOTEBOOK_KIND.kind, ['nb-1']);
      server.use(getKindSearchHandler(NOTEBOOK_KIND, [{ name: 'nb-1', title: 'Q2 latency regression' }]));

      render(<DashboardTabs />);

      // Recent is empty, so the card lands on Starred.
      const row = await screen.findByRole('link', { name: /^Q2 latency regression/ });
      expect(within(row).getByText('Notebooks')).toBeInTheDocument();
    });
  });

  it('lists the starred objects that loaded under a retryable warning when the dashboard search fails', async () => {
    setMockStarredDashboards(['starred-1']);
    setMockStarred(MOCK_APP_KIND.group, MOCK_APP_KIND.kind, ['t1']);
    server.use(
      http.get(searchRoute, () => HttpResponse.json({}, { status: 500 })),
      ...getAppKindHandlers(MOCK_APP_KIND, [{ name: 't1', title: 'Capacity review' }])
    );

    const { user } = render(<DashboardTabs />);

    // Recent is empty, so the card lands on Starred.
    expect(await screen.findByRole('link', { name: /^Capacity review/ })).toBeInTheDocument();
    // The dashboard search may fail after the app row shows
    expect(await screen.findByText('Could not load starred dashboards')).toBeInTheDocument();
    expect(screen.queryByText('Starred Dashboard 1')).not.toBeInTheDocument();

    server.use(getCustomSearchHandler(starredHits));
    await user.click(screen.getByRole('button', { name: /retry/i }));

    expect(await screen.findByText('Starred Dashboard 1')).toBeInTheDocument();
    expect(screen.queryByText('Could not load starred dashboards')).not.toBeInTheDocument();
    expect(screen.getByRole('link', { name: /^Capacity review/ })).toBeInTheDocument();
  });

  it('offers the full dashboard list from the dashboard tabs only', async () => {
    setMockStarredDashboards(['starred-1']);

    const { user } = render(<DashboardTabs />);

    // Recent is empty, so the card lands on Starred.
    await screen.findByRole('tab', { name: /starred/i, selected: true });
    expect(screen.getByRole('link', { name: /view all dashboards/i })).toHaveAttribute('href', '/dashboards');

    await user.click(screen.getByRole('tab', { name: /recent/i }));

    expect(screen.queryByRole('link', { name: /view all dashboards/i })).not.toBeInTheDocument();
  });

  describe('empty Recent activity tab', () => {
    // LinkButton renders a plain <a href>; clicking it would trigger a real jsdom navigation
    // (console.error -> jest-fail-on-console). Route anchor clicks through the SPA history the
    // way the app does so the onClick fires without navigating.
    beforeEach(() => {
      document.addEventListener('click', interceptLinkClicks);
    });

    afterEach(() => {
      document.removeEventListener('click', interceptLinkClicks);
    });

    it('offers to create a dashboard when the user may, reports the empty display and has no clear action', async () => {
      jest
        .spyOn(contextSrv, 'hasPermission')
        .mockImplementation((action: string) => action === AccessControlAction.DashboardsCreate);

      const { user } = render(<DashboardTabs />);

      expect(await screen.findByText('No recent activity yet. Pages you visit will show up here.')).toBeInTheDocument();
      expect(screen.queryByRole('button', { name: /clear recent activity/i })).not.toBeInTheDocument();
      // Displayed with an empty history still counts as shown.
      expect(jest.mocked(recentActivityShown)).toHaveBeenCalledWith(expect.objectContaining({ total_count: 0 }));

      const create = screen.getByRole('link', { name: /create your first dashboard/i });
      expect(create).toHaveAttribute('href', '/dashboard/new');
      await user.click(create);
      expect(jest.mocked(ctaClicked)).toHaveBeenCalledWith({
        surface: 'recent_tab',
        action: 'create_dashboard',
        placement: 'empty_state',
      });
    });

    it('offers to browse dashboards when the user may not create one', async () => {
      jest.spyOn(contextSrv, 'hasPermission').mockReturnValue(false);

      const { user } = render(<DashboardTabs />);

      const browse = await screen.findByRole('link', { name: /browse dashboards/i });
      expect(browse).toHaveAttribute('href', '/dashboards');
      expect(screen.queryByRole('link', { name: /create your first dashboard/i })).not.toBeInTheDocument();
      await user.click(browse);
      expect(jest.mocked(ctaClicked)).toHaveBeenCalledWith({
        surface: 'recent_tab',
        action: 'browse_dashboards',
        placement: 'empty_state',
      });
    });
  });

  it('stays on a manually selected empty tab instead of bouncing back', async () => {
    seedRecent(['recent-1', 'recent-2']);
    setMockStarredDashboards([]);

    const { user } = render(<DashboardTabs />);

    expect(await screen.findByRole('tab', { name: /recent/i, selected: true })).toBeInTheDocument();

    await user.click(screen.getByRole('tab', { name: /starred/i }));

    expect(screen.getByRole('tab', { name: /starred/i })).toHaveAttribute('aria-selected', 'true');
    expect(await screen.findByText('Your starred dashboards will appear here.')).toBeInTheDocument();
  });

  it('shows counter badges with correct counts', async () => {
    seedRecent(['recent-1', 'recent-2']);
    setMockStarredDashboards(['starred-1', 'starred-2', 'starred-3']);

    render(<DashboardTabs />);

    expect(await screen.findByRole('tab', { name: /recent.*2/i })).toBeInTheDocument();
    expect(await screen.findByRole('tab', { name: /starred.*3/i })).toBeInTheDocument();
  });

  describe('Starred folders', () => {
    beforeEach(() => {
      setMockStarredFolders(['folder-1']);
      server.use(
        getCustomSearchHandler([
          ...starredHits,
          makeDashboardHit({ name: 'folder-1', title: 'Starred Folder', resource: 'folders' }),
        ])
      );
    });

    afterEach(() => {
      setMockStarredFolders([]);
    });

    it('lists a starred folder as starred and drops it once unstarred', async () => {
      const { user } = render(<DashboardTabs />);

      // Recent is empty, so the card lands on Starred.
      expect(await screen.findByRole('tab', { name: /starred.*1/i, selected: true })).toBeInTheDocument();
      await user.click(await screen.findByRole('button', { name: 'Unmark "Starred Folder" as favorite' }));

      await waitFor(() => expect(screen.queryByText('Starred Folder')).not.toBeInTheDocument());
      expect(screen.getByRole('tab', { name: /starred.*0/i })).toBeInTheDocument();
    });

    it('ignores a folder uid starred under the dashboard kind', async () => {
      // What the star button used to record for a folder row; the folder is no longer starred as a folder, while
      // another one is, so the search spans both kinds.
      setMockStarredFolders(['folder-2']);
      setMockStarredDashboards(['folder-1', 'starred-1']);
      server.use(
        getCustomSearchHandler([
          ...starredHits,
          makeDashboardHit({ name: 'folder-1', title: 'Starred Folder', resource: 'folders' }),
          makeDashboardHit({ name: 'folder-2', title: 'Other Folder', resource: 'folders' }),
        ])
      );

      render(<DashboardTabs />);

      expect(await screen.findByText('Other Folder')).toBeInTheDocument();
      expect(screen.getByText('Starred Dashboard 1')).toBeInTheDocument();
      expect(screen.queryByText('Starred Folder')).not.toBeInTheDocument();
      expect(screen.getByRole('tab', { name: /starred.*2/i })).toBeInTheDocument();
    });

    // A dashboard and a folder may share a uid; each is its own row, keyed by kind, or React warns about duplicate
    // keys and the console guard fails the test
    it('lists a dashboard and a folder that share a uid as two rows', async () => {
      setMockStarredFolders(['shared']);
      setMockStarredDashboards(['shared']);
      server.use(
        getCustomSearchHandler([
          makeDashboardHit({ name: 'shared', title: 'Shared Dashboard' }),
          makeDashboardHit({ name: 'shared', title: 'Shared Folder', resource: 'folders' }),
        ])
      );

      render(<DashboardTabs />);

      expect(await screen.findByText('Shared Dashboard')).toBeInTheDocument();
      expect(screen.getByText('Shared Folder')).toBeInTheDocument();
      expect(screen.getByRole('tab', { name: /starred.*2/i })).toBeInTheDocument();
    });
  });

  it('keeps the rows up while a star toggle re-searches instead of flashing a loader', async () => {
    setMockStarredDashboards(['starred-1', 'starred-2']);

    const { user } = render(<DashboardTabs />);

    const unstar = await screen.findByRole('button', { name: 'Unmark "Starred Dashboard 1" as favorite' });
    // The re-search never answers, so the state it leaves on screen is the one the user sees in between.
    server.use(http.get(searchRoute, () => new Promise(() => {})));

    await user.click(unstar);

    expect(await screen.findByRole('button', { name: 'Mark "Starred Dashboard 1" as favorite' })).toBeInTheDocument();
    expect(screen.getByText('Starred Dashboard 1')).toBeInTheDocument();
    expect(screen.getByText('Starred Dashboard 2')).toBeInTheDocument();
    expect(screen.queryByText('Loading starred dashboards...')).not.toBeInTheDocument();
  });

  describe('Most used tab', () => {
    beforeEach(() => {
      config.licenseInfo.enabledFeatures = { analytics: true };
      // Recent non-empty keeps the card on the Recent tab unless a test says otherwise.
      seedRecent(['recent-1', 'recent-2']);
    });

    it('renders Most used tab when analytics feature is enabled', async () => {
      render(<DashboardTabs />);

      expect(await screen.findByRole('tab', { name: /most used/i })).toBeInTheDocument();
    });

    it('does not render Most used tab when analytics feature is disabled', async () => {
      config.licenseInfo.enabledFeatures = {};

      render(<DashboardTabs />);

      expect(await screen.findByText('Recent Dashboard 1')).toBeInTheDocument();

      expect(screen.queryByRole('tab', { name: /most used/i })).not.toBeInTheDocument();
    });

    it('does not render dashboards with no views in the last 30 days', async () => {
      const { user } = render(<DashboardTabs />);

      await user.click(await screen.findByRole('tab', { name: /most used/i }));

      expect(await screen.findByText('Most Used Dashboard 1')).toBeInTheDocument();
      expect(screen.queryByText('Most Used Dashboard 3')).not.toBeInTheDocument();
    });

    it('auto-switches to Most used when recent is empty and most-used has items', async () => {
      seedHistory([]);

      render(<DashboardTabs />);

      expect(await screen.findByRole('tab', { name: /most used/i, selected: true })).toBeInTheDocument();

      expect(await screen.findByText('Most Used Dashboard 1')).toBeInTheDocument();
      expect(screen.getByText('Most Used Dashboard 2')).toBeInTheDocument();
    });

    it('stays on Recent when recent has items even with most-used available', async () => {
      render(<DashboardTabs />);

      expect(await screen.findByText('Recent Dashboard 1')).toBeInTheDocument();

      expect(screen.getByRole('tab', { name: /recent/i })).toHaveAttribute('aria-selected', 'true');
    });

    it('tracks clicks on a dashboard in the Most used tab', async () => {
      const { user } = render(<DashboardTabs />);

      await user.click(await screen.findByRole('tab', { name: /most used/i }));
      await user.click(await screen.findByText('Most Used Dashboard 1'));

      expect(jest.mocked(reportInteraction)).toHaveBeenCalledWith(
        'grafana_browse_dashboards_page_click_list_item',
        expect.objectContaining({ source: 'homepage_mostUsedTab' })
      );
    });

    it('lets the user star a dashboard row, which updates the Starred tab', async () => {
      const { user } = render(<DashboardTabs />);

      await user.click(await screen.findByRole('tab', { name: /most used/i }));
      expect(screen.getByRole('tab', { name: /starred.*0/i })).toBeInTheDocument();

      await user.click(await screen.findByRole('button', { name: 'Mark "Most Used Dashboard 1" as favorite' }));

      expect(
        await screen.findByRole('button', { name: 'Unmark "Most Used Dashboard 1" as favorite' })
      ).toBeInTheDocument();
      expect(await screen.findByRole('tab', { name: /starred.*1/i })).toBeInTheDocument();
    });
  });

  describe('Recent activity', () => {
    beforeEach(() => {
      setDataSourceInstanceSettings({ loki: makeDataSourceSettings('loki-uid', 'Ops Logs', 'loki') });
    });

    const exploreSearch = `?schemaVersion=1&panes=${encodeURIComponent(
      JSON.stringify({
        abc: {
          datasource: 'loki-uid',
          queries: [{ refId: 'A', expr: '{service_name="api"}' }],
          range: { from: 'now-1h', to: 'now' },
        },
      })
    )}`;
    const exploreEntry: PageHistoryEntry = {
      kind: 'explore',
      session: 'abc',
      pathname: '/explore',
      search: exploreSearch,
      lastVisited: Date.now() - 2 * 60 * 60 * 1000,
    };
    const recentDashboardEntry = dashboardEntry('recent-1', '?from=now-90d&to=now&var-Plugin=finnhub');
    const alertingEntry: PageHistoryEntry = {
      kind: 'alerting',
      pathname: '/alerting/list',
      search: '?search=firing',
      lastVisited: Date.now() - 30_000,
    };
    const appEntry: PageHistoryEntry = {
      kind: 'app',
      pathname: '/a/grafana-irm-app/incidents/5987',
      search: '?tab=timeline',
      lastVisited: Date.now() - 10_000,
      title: 'Incidents',
    };
    const navBarTree = [
      { text: 'Alerting', url: '/alerting', children: [{ text: 'Alert rules', url: '/alerting/list' }] },
    ];

    it('lists visited pages with their restored state, newest first', async () => {
      seedHistory([appEntry, exploreEntry, recentDashboardEntry, alertingEntry]);

      const { user } = render(<DashboardTabs />, { preloadedState: { navBarTree } });

      expect(await screen.findByRole('tab', { name: /recent.*4/i, selected: true })).toBeInTheDocument();

      const links = within(screen.getByRole('list')).getAllByRole('link');
      expect(links.map((link) => link.getAttribute('href'))).toEqual([
        '/a/grafana-irm-app/incidents/5987?tab=timeline',
        `/explore${exploreSearch}`,
        '/d/recent-1/x?from=now-90d&to=now&var-Plugin=finnhub',
        '/alerting/list?search=firing',
      ]);

      // Row formatting is toRow's and tested with it; this only proves a row's URL state reaches the subtitle.
      expect(screen.getByRole('link', { name: /Recent Dashboard 1/ })).toHaveTextContent(
        'Last 90 days · Plugin=finnhub'
      );

      // Kind badges are icon-only; the kind is their accessible name and tooltip.
      const list = within(screen.getByRole('list'));
      expect(list.getByRole('img', { name: 'Dashboard' })).toBeInTheDocument();
      expect(list.getByRole('img', { name: 'Alerting' })).toBeInTheDocument();
      expect(list.getByRole('img', { name: 'App' })).toBeInTheDocument();
      expect(list.getByRole('img', { name: 'Explore' })).toBeInTheDocument();

      // The kind filter covers the whole history; "All" is active until one is picked.
      const filter = screen.getByRole('combobox', { name: /show only/i });
      expect(filter).toHaveValue('All');
      await user.click(filter);
      const options = await screen.findAllByRole('option');
      expect(options.map((option) => option.textContent)).toEqual(['All', 'Dashboards', 'Explore', 'Alerting', 'Apps']);
      await user.keyboard('{Escape}');

      // One exposure per display, counting the whole history.
      expect(jest.mocked(recentActivityShown)).toHaveBeenCalledTimes(1);
      expect(jest.mocked(recentActivityShown)).toHaveBeenCalledWith({
        total_count: 4,
        folder_count: 0,
        notebook_count: 0,
        playlist_count: 0,
        page_count: 0,
        dashboard_count: 1,
        explore_count: 1,
        alerting_count: 1,
        app_count: 1,
        filter: 'all',
      });
    });

    it('filters by kind without refetching, remembers the choice and offers only kinds with pages', async () => {
      seedHistory([exploreEntry, recentDashboardEntry]);

      const { user } = render(<DashboardTabs />);

      const filter = await screen.findByRole('combobox', { name: /show only/i });
      await user.click(filter);
      expect(await screen.findAllByRole('option')).toHaveLength(3);
      expect(screen.queryByRole('option', { name: 'Alerting' })).not.toBeInTheDocument();
      expect(screen.queryByRole('option', { name: 'Apps' })).not.toBeInTheDocument();

      await user.click(screen.getByRole('option', { name: 'Explore' }));

      expect(within(screen.getByRole('list')).getAllByRole('link')).toHaveLength(1);
      expect(screen.getByRole('link', { name: /^Ops Logs/ })).toBeInTheDocument();
      expect(filter).toHaveValue('Explore');
      expect(window.localStorage.getItem(FILTER_KEY)).toBe('explore');
      expect(jest.mocked(recentActivityFilterChanged)).toHaveBeenCalledWith({ filter: 'explore' });
      expect(jest.mocked(pageHistorySrv.getEntries)).toHaveBeenCalledTimes(1);
      // The counter says what the list shows; the options follow the whole history.
      expect(screen.getByRole('tab', { name: /recent.*1/i })).toBeInTheDocument();
      await user.click(filter);
      expect(await screen.findByRole('option', { name: 'Dashboards' })).toBeInTheDocument();
      await user.keyboard('{Escape}');

      // A click under a kind filter says so: the kind was forced and the position counts within it.
      await user.click(screen.getByRole('link', { name: /^Ops Logs/ }));
      expect(jest.mocked(ctaClicked)).toHaveBeenCalledWith(
        expect.objectContaining({ action: 'open_page', page_kind: 'explore', position: 0, filter: 'explore' })
      );
    });

    it('hides the filter when every page is of one kind but keeps the clear action', async () => {
      seedHistory([recentDashboardEntry, dashboardEntry('recent-2')]);

      render(<DashboardTabs />);

      expect(await screen.findByRole('button', { name: /clear recent activity/i })).toBeInTheDocument();
      expect(screen.queryByRole('combobox', { name: /show only/i })).not.toBeInTheDocument();
    });

    it('shows the time column while a shown row has a visit time, blank on seeded rows; the filter decides', async () => {
      const seeded: PageHistoryEntry = { kind: 'dashboard', uid: 'recent-1', pathname: '/d/recent-1/x', search: '' };
      seedHistory([exploreEntry, seeded]);

      const { user } = render(<DashboardTabs />);

      // The Explore row has a time, so every row keeps the column; the seeded row's cell stays blank.
      const seededRow = (await screen.findByRole('link', { name: /Recent Dashboard 1/ })).closest('li')!;
      const exploreRow = screen.getByRole('link', { name: /^Ops Logs/ }).closest('li')!;
      expect(screen.getAllByTestId('time-ago')).toHaveLength(2);
      expect(within(seededRow).getByTestId('time-ago')).toBeEmptyDOMElement();
      expect(within(exploreRow).getByTestId('time-ago')).toHaveTextContent(/ago/);

      const filter = screen.getByRole('combobox', { name: /show only/i });
      await user.click(filter);
      await user.click(await screen.findByRole('option', { name: 'Dashboards' }));
      expect(screen.getByRole('link', { name: /Recent Dashboard 1/ })).toBeInTheDocument();
      expect(screen.queryByTestId('time-ago')).not.toBeInTheDocument();

      await user.click(filter);
      await user.click(await screen.findByRole('option', { name: 'All' }));
      expect(screen.getAllByTestId('time-ago')).toHaveLength(2);
    });

    it('shows a description icon only on dashboard rows that have one', async () => {
      seedHistory([recentDashboardEntry, dashboardEntry('recent-2')]);
      server.use(
        getCustomSearchHandler([
          makeDashboardHit({ name: 'recent-1', title: 'Recent Dashboard 1', description: 'Service health' }),
          makeDashboardHit({ name: 'recent-2', title: 'Recent Dashboard 2' }),
        ])
      );

      render(<DashboardTabs />);

      await screen.findByRole('link', { name: /Recent Dashboard 2/ });
      const described = screen.getByRole('link', { name: /Recent Dashboard 1/ }).closest('li')!;
      expect(screen.getAllByLabelText('Description')).toHaveLength(1);
      expect(within(described).getByLabelText('Description')).toBeInTheDocument();
    });

    it('lets the user star a dashboard row, which updates the Starred tab', async () => {
      seedHistory([exploreEntry, recentDashboardEntry]);

      const { user } = render(<DashboardTabs />);

      const star = await screen.findByRole('button', { name: 'Mark "Recent Dashboard 1" as favorite' });
      expect(screen.getAllByRole('button', { name: /as favorite/ })).toHaveLength(1);
      expect(screen.getByRole('tab', { name: /starred.*0/i })).toBeInTheDocument();

      await user.click(star);

      expect(
        await screen.findByRole('button', { name: 'Unmark "Recent Dashboard 1" as favorite' })
      ).toBeInTheDocument();
      expect(await screen.findByRole('tab', { name: /starred.*1/i })).toBeInTheDocument();
    });

    it('drops dashboards the user can no longer see', async () => {
      const gone: PageHistoryEntry[] = Array.from({ length: 3 }, (_, i) => dashboardEntry(`gone-${i}`));
      seedHistory([...gone, exploreEntry]);

      render(<DashboardTabs />);

      expect(await screen.findByRole('tab', { name: /recent.*1/i, selected: true })).toBeInTheDocument();
      const rows = within(screen.getByRole('list'));
      expect(rows.getByRole('link', { name: /^Ops Logs/ })).toBeInTheDocument();
      expect(rows.getAllByRole('link')).toHaveLength(1);
    });

    it('tracks the tab switch and row clicks', async () => {
      seedHistory([exploreEntry]);

      const { user } = render(<DashboardTabs />);

      await user.click(await screen.findByRole('tab', { name: /starred/i }));
      expect(jest.mocked(recentActivityShown)).toHaveBeenCalledTimes(1);
      await user.click(screen.getByRole('tab', { name: /^recent/i }));
      expect(jest.mocked(tabChanged)).toHaveBeenLastCalledWith({ tab: 'recent' });
      // Shown again: the user came back to it.
      expect(jest.mocked(recentActivityShown)).toHaveBeenCalledTimes(2);

      await user.click(screen.getByRole('link', { name: /^Ops Logs/ }));
      expect(jest.mocked(ctaClicked)).toHaveBeenCalledWith({
        surface: 'recent_tab',
        action: 'open_page',
        placement: 'list',
        page_kind: 'explore',
        position: 0,
        filter: 'all',
      });
    });

    it('clears the history, reports what was cleared, resets the filter and reloads the tab', async () => {
      window.localStorage.setItem(FILTER_KEY, 'explore');
      seedHistory([exploreEntry, recentDashboardEntry, alertingEntry]);

      const { user } = render(<DashboardTabs />);
      expect(await screen.findByRole('combobox', { name: /show only/i })).toHaveValue('Explore');

      jest.mocked(pageHistorySrv.clear).mockImplementation(async () => seedHistory([]));
      await user.click(screen.getByRole('button', { name: /clear recent activity/i }));

      // Counts cover the whole history, not the filtered rows.
      expect(jest.mocked(clearHistoryClicked)).toHaveBeenCalledWith({ dashboard_count: 1, total_count: 3 });
      expect(await screen.findByText('No recent activity yet. Pages you visit will show up here.')).toBeInTheDocument();
      expect(screen.queryByRole('button', { name: /clear recent activity/i })).not.toBeInTheDocument();
      expect(window.localStorage.getItem(FILTER_KEY)).toBe('all');
    });

    it('ignores a stored filter that no longer matches any page', async () => {
      window.localStorage.setItem(FILTER_KEY, 'explore');
      seedHistory([recentDashboardEntry, alertingEntry]);

      const { user } = render(<DashboardTabs />, { preloadedState: { navBarTree } });

      expect(await screen.findByRole('link', { name: /Recent Dashboard 1/ })).toBeInTheDocument();
      expect(screen.getByRole('link', { name: /Alert rules/ })).toBeInTheDocument();
      const filter = screen.getByRole('combobox', { name: /show only/i });
      expect(filter).toHaveValue('All');
      await user.click(filter);
      expect(await screen.findByRole('option', { name: 'All' })).toBeInTheDocument();
      expect(screen.queryByRole('option', { name: 'Explore' })).not.toBeInTheDocument();
    });

    it('shows a retryable error when the dashboard lookup fails', async () => {
      seedHistory([recentDashboardEntry]);
      server.use(http.get(searchRoute, () => HttpResponse.json({}, { status: 500 })));

      const { user } = render(<DashboardTabs />);

      expect(await screen.findByText('Could not load your recent activity')).toBeInTheDocument();
      expect(screen.queryByRole('button', { name: /clear recent activity/i })).not.toBeInTheDocument();

      server.use(getCustomSearchHandler(recentHits));
      await user.click(screen.getByRole('button', { name: /retry/i }));

      expect(await screen.findByRole('link', { name: /Recent Dashboard 1/ })).toBeInTheDocument();
      expect(screen.getByRole('tab', { name: /recent/i })).toHaveAttribute('aria-selected', 'true');
    });

    describe('playlists', () => {
      const playlistEntry: PageHistoryEntry = {
        kind: 'playlist',
        uid: 'pl-1',
        pathname: '/playlists/edit/pl-1',
        search: '',
        lastVisited: Date.now() - 30_000,
      };
      const playlistsRoute = '*/apis/playlist.grafana.app/*/namespaces/*/playlists';

      it('titles a playlist row with the playlist name', async () => {
        seedHistory([playlistEntry]);
        server.use(
          http.get(playlistsRoute, () =>
            HttpResponse.json({ items: [{ metadata: { name: 'pl-1' }, spec: { title: 'NOC wall', interval: '5m' } }] })
          )
        );

        render(<DashboardTabs />);

        expect(await screen.findByRole('link', { name: /NOC wall/ })).toBeInTheDocument();
        expect(jest.mocked(recentActivityShown)).toHaveBeenCalledWith(
          expect.objectContaining({ total_count: 1, playlist_count: 1, folder_count: 0, notebook_count: 0 })
        );
      });

      it('drops playlist rows but keeps the rest when playlist access is denied', async () => {
        seedHistory([recentDashboardEntry, playlistEntry]);
        server.use(http.get(playlistsRoute, () => HttpResponse.json({}, { status: 403 })));

        render(<DashboardTabs />);

        expect(await screen.findByRole('link', { name: /Recent Dashboard 1/ })).toBeInTheDocument();
        expect(screen.queryByText('Could not load your recent activity')).not.toBeInTheDocument();
        expect(screen.queryByRole('link', { name: /playlist/i })).not.toBeInTheDocument();
      });

      it('still shows the retryable error when the playlist lookup fails for another reason', async () => {
        seedHistory([recentDashboardEntry, playlistEntry]);
        server.use(http.get(playlistsRoute, () => HttpResponse.json({}, { status: 500 })));

        render(<DashboardTabs />);

        expect(await screen.findByText('Could not load your recent activity')).toBeInTheDocument();
      });
    });
  });
});
