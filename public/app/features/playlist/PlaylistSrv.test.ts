import { type Store } from 'redux';
import configureMockStore from 'redux-mock-store';

import { locationService } from '@grafana/runtime';
import { setStore } from 'app/store/store';

import { type Playlist } from '../../api/clients/playlist/v1';
import { type DashboardQueryResult } from '../search/service/types';

import { PlaylistSrv } from './PlaylistSrv';
import { type PlaylistItemUI } from './types';
import { loadDashboards } from './utils';

jest.mock('./utils', () => ({
  ...jest.requireActual('./utils'),
  loadDashboards: jest.fn((items: PlaylistItemUI[]) => {
    return Promise.resolve(
      items.map((v) => ({
        ...v, // same item with dashboard URLs filled in
        dashboards: [{ url: `/url/to/${v.value}` } as unknown as DashboardQueryResult],
      }))
    );
  }),
}));

const loadDashboardsMock = jest.mocked(loadDashboards);

const mockPlaylist: Playlist = {
  apiVersion: 'playlist.grafana.app/v1',
  kind: 'Playlist',
  spec: {
    interval: '1s',
    title: 'The display',
    items: [
      { type: 'dashboard_by_uid', value: 'aaa' },
      { type: 'dashboard_by_uid', value: 'bbb' },
    ],
  },
  metadata: {
    name: 'xyz',
  },
  status: {},
};

const mockStore = configureMockStore();

setStore(
  mockStore({
    location: {},
  }) as Store
);

function createPlaylistSrv(): PlaylistSrv {
  locationService.push('/playlists/foo');
  return new PlaylistSrv();
}

const mockWindowLocation = (): [jest.Mock, () => void] => {
  const win: typeof globalThis = window;
  const oldLocation = win.location;
  const hrefMock = jest.fn();

  // JSDom defines window in a way that you cannot tamper with location so this seems to be the only way to change it.
  // https://github.com/facebook/jest/issues/5124#issuecomment-446659510
  //@ts-ignore
  delete win.location;

  win.location = {} as Location;

  // Only mocking href as that is all this test needs, but otherwise there is lots of things missing, so keep that
  // in mind if this is reused.
  Object.defineProperty(window.location, 'href', {
    set: hrefMock,
    get: hrefMock,
  });
  const unmock = () => {
    win.location = oldLocation;
  };
  return [hrefMock, unmock];
};

describe('PlaylistSrv', () => {
  let srv: PlaylistSrv;
  let hrefMock: jest.Mock;
  let unmockLocation: () => void;
  const initialUrl = 'http://localhost/playlist';

  beforeEach(() => {
    jest.clearAllMocks();

    srv = createPlaylistSrv();
    [hrefMock, unmockLocation] = mockWindowLocation();

    // This will be cached in the srv when start() is called
    hrefMock.mockReturnValue(initialUrl);
  });

  afterEach(() => {
    unmockLocation();
  });

  it('runs all dashboards in cycle and reloads page after 3 cycles', async () => {
    await srv.start(mockPlaylist);

    for (let i = 0; i < 6; i++) {
      srv.next();
    }

    expect(hrefMock).toHaveBeenCalledTimes(2);
    expect(hrefMock).toHaveBeenLastCalledWith(initialUrl);
  });

  it('keeps the refresh counter value after restarting', async () => {
    await srv.start(mockPlaylist);

    // 1 complete loop
    for (let i = 0; i < 3; i++) {
      srv.next();
    }

    srv.stop();
    await srv.start(mockPlaylist);

    // Another 2 loops
    for (let i = 0; i < 4; i++) {
      srv.next();
    }

    expect(hrefMock).toHaveBeenCalledTimes(3);
    expect(hrefMock).toHaveBeenLastCalledWith(initialUrl);
  });

  it('Should stop playlist when navigating away', async () => {
    await srv.start(mockPlaylist);

    locationService.push('/datasources');

    expect(srv.state.isPlaying).toBe(false);
  });

  it('storeUpdated should not stop playlist when navigating to next dashboard', async () => {
    await srv.start(mockPlaylist);

    // eslint-disable-next-line
    expect((srv as any).validPlaylistUrl).toBe('/url/to/aaa');

    srv.next();

    // eslint-disable-next-line
    expect((srv as any).validPlaylistUrl).toBe('/url/to/bbb');
    expect(srv.state.isPlaying).toBe(true);
  });

  it('uses each item own interval and falls back to the global interval', async () => {
    const getValidUrl = () => (srv as any).validPlaylistUrl; // eslint-disable-line @typescript-eslint/no-explicit-any

    const playlist: Playlist = {
      ...mockPlaylist,
      spec: {
        interval: '1s',
        title: 'The display',
        items: [
          { type: 'dashboard_by_uid', value: 'aaa', interval: '10s' },
          { type: 'dashboard_by_uid', value: 'bbb' },
        ],
      },
    };

    jest.useFakeTimers();
    try {
      await srv.start(playlist);
      expect(getValidUrl()).toBe('/url/to/aaa');

      // aaa has its own 10s interval, so 1s (the global) must not advance it.
      jest.advanceTimersByTime(1000);
      expect(getValidUrl()).toBe('/url/to/aaa');

      jest.advanceTimersByTime(9000);
      expect(getValidUrl()).toBe('/url/to/bbb');

      // bbb has no interval, so it uses the global 1s.
      jest.advanceTimersByTime(1000);
      expect(getValidUrl()).toBe('/url/to/aaa');
    } finally {
      srv.stop();
      jest.useRealTimers();
    }
  });

  it('does not crash on an invalid per-item interval and falls back to the global one', async () => {
    const getValidUrl = () => (srv as any).validPlaylistUrl; // eslint-disable-line @typescript-eslint/no-explicit-any

    const playlist: Playlist = {
      ...mockPlaylist,
      spec: {
        interval: '1s',
        title: 'The display',
        items: [
          { type: 'dashboard_by_uid', value: 'aaa', interval: 'not-an-interval' },
          { type: 'dashboard_by_uid', value: 'bbb' },
        ],
      },
    };

    jest.useFakeTimers();
    try {
      await srv.start(playlist);
      expect(srv.state.isPlaying).toBe(true);
      expect(getValidUrl()).toBe('/url/to/aaa');

      jest.advanceTimersByTime(1000);
      expect(getValidUrl()).toBe('/url/to/bbb');
    } finally {
      srv.stop();
      jest.useRealTimers();
    }
  });

  it('keeps playing a saved interval with a stray trailing space instead of falling back to 5m', async () => {
    const getValidUrl = () => (srv as any).validPlaylistUrl; // eslint-disable-line @typescript-eslint/no-explicit-any

    jest.useFakeTimers();
    try {
      await srv.start({ ...mockPlaylist, spec: { ...mockPlaylist.spec!, interval: '1s ' } });
      expect(getValidUrl()).toBe('/url/to/aaa');

      jest.advanceTimersByTime(1000);
      expect(getValidUrl()).toBe('/url/to/bbb');
    } finally {
      srv.stop();
      jest.useRealTimers();
    }
  });

  it('applies each item URL parameters without leaking them to the next dashboard', async () => {
    locationService.push('/playlists/foo?kiosk&orgId=1&auth_token=temporary&forceLogin=true');
    const playlist: Playlist = {
      ...mockPlaylist,
      spec: {
        ...mockPlaylist.spec!,
        items: [
          {
            type: 'dashboard_by_uid',
            value: 'aaa',
            dashboardView: {
              queryString:
                'https://grafana.example.com/d/aaa/name?var-host=host1&var-host=host1-replica&from=now-6h&orgId=2',
            },
          },
          {
            type: 'dashboard_by_uid',
            value: 'bbb',
            dashboardView: { queryString: 'var-host=host2&from=now-24h' },
          },
        ],
      },
    };

    await srv.start(playlist);

    expect(locationService.getSearchObject()).toEqual({
      kiosk: true,
      orgId: '1',
      'var-host': ['host1', 'host1-replica'],
      from: 'now-6h',
    });

    srv.next();
    expect(locationService.getSearchObject()).toEqual({
      kiosk: true,
      orgId: '1',
      'var-host': 'host2',
      from: 'now-24h',
    });
  });

  it('merges dashboard URL parameters with item overrides', async () => {
    loadDashboardsMock.mockResolvedValueOnce([
      {
        type: 'dashboard_by_uid',
        value: 'aaa',
        dashboardView: { queryString: 'from=now-6h' },
        dashboards: [{ url: '/url/to/aaa?refresh=30s&from=now-1h' } as DashboardQueryResult],
      },
    ]);

    await srv.start({
      ...mockPlaylist,
      spec: {
        ...mockPlaylist.spec!,
        items: [{ type: 'dashboard_by_uid', value: 'aaa', dashboardView: { queryString: 'from=now-6h' } }],
      },
    });

    expect(locationService.getSearchObject()).toEqual({ refresh: '30s', from: 'now-6h' });
  });

  it('applies a tag item dashboard view to every dashboard it resolves', async () => {
    const dashboardView = { queryString: 'var-region=us-east-1&from=now-2h' };
    loadDashboardsMock.mockResolvedValueOnce([
      {
        type: 'dashboard_by_tag',
        value: 'operations',
        dashboardView,
        dashboards: [
          { url: '/url/to/first' } as DashboardQueryResult,
          { url: '/url/to/second' } as DashboardQueryResult,
        ],
      },
    ]);

    await srv.start({
      ...mockPlaylist,
      spec: {
        ...mockPlaylist.spec!,
        items: [{ type: 'dashboard_by_tag', value: 'operations', dashboardView }],
      },
    });

    expect(locationService.getSearchObject()).toEqual({ 'var-region': 'us-east-1', from: 'now-2h' });
    srv.next();
    expect(locationService.getSearchObject()).toEqual({ 'var-region': 'us-east-1', from: 'now-2h' });
  });

  it('does not enter the playing state when the playlist has no items', async () => {
    await srv.start({ ...mockPlaylist, spec: { ...mockPlaylist.spec!, items: [] } });

    expect(srv.state.isPlaying).toBe(false);
  });

  it('does not enter the playing state when no dashboards resolve', async () => {
    loadDashboardsMock.mockResolvedValueOnce(mockPlaylist.spec!.items.map((v) => ({ ...v, dashboards: [] })));

    await srv.start(mockPlaylist);

    expect(srv.state.isPlaying).toBe(false);
  });

  it('rejects without entering the playing state when loading dashboards fails', async () => {
    loadDashboardsMock.mockRejectedValueOnce(new Error('boom'));

    await expect(srv.start(mockPlaylist)).rejects.toThrow('boom');
    expect(srv.state.isPlaying).toBe(false);
  });

  it('keeps a single clean playback when start() calls overlap', async () => {
    locationService.push('/playlists/foo?kiosk');
    const getValidUrl = () => (srv as any).validPlaylistUrl; // eslint-disable-line @typescript-eslint/no-explicit-any

    let resolveA: (items: PlaylistItemUI[]) => void = () => {};
    let resolveB: (items: PlaylistItemUI[]) => void = () => {};
    loadDashboardsMock
      .mockReturnValueOnce(new Promise<PlaylistItemUI[]>((res) => (resolveA = res)))
      .mockReturnValueOnce(new Promise<PlaylistItemUI[]>((res) => (resolveB = res)));

    const playlistA: Playlist = {
      ...mockPlaylist,
      spec: { ...mockPlaylist.spec!, items: [{ type: 'dashboard_by_uid', value: 'a' }] },
    };
    const playlistB: Playlist = {
      ...mockPlaylist,
      spec: { ...mockPlaylist.spec!, items: [{ type: 'dashboard_by_uid', value: 'b' }] },
    };

    jest.useFakeTimers();
    try {
      const pA = srv.start(playlistA);
      const pB = srv.start(playlistB);

      // Resolve A first, then B — the later-resolving start wins and tears down the earlier.
      resolveA([{ type: 'dashboard_by_uid', value: 'a', dashboards: [{ url: '/url/to/a' } as DashboardQueryResult] }]);
      await pA;
      // The page URL changes while loads are pending (and start A navigates), so it's no longer where playback began.
      hrefMock.mockReturnValue('http://localhost/url/to/a');
      resolveB([{ type: 'dashboard_by_uid', value: 'b', dashboards: [{ url: '/url/to/b' } as DashboardQueryResult] }]);
      await pB;

      expect(srv.state.isPlaying).toBe(true);
      expect(getValidUrl()).toBe('/url/to/b');
      expect(locationService.getSearchObject()).toMatchObject({ kiosk: true });
      expect((srv as any).startUrl).toBe(initialUrl); // eslint-disable-line @typescript-eslint/no-explicit-any
      // Start A's timeout was cleaned up, not leaked.
      expect(jest.getTimerCount()).toBe(1);
    } finally {
      srv.stop();
      jest.useRealTimers();
    }
  });

  it('keeps the URL playback was started from when the page changes while dashboards load', async () => {
    let resolveLoad: (items: PlaylistItemUI[]) => void = () => {};
    loadDashboardsMock.mockReturnValueOnce(new Promise<PlaylistItemUI[]>((res) => (resolveLoad = res)));

    const promise = srv.start(mockPlaylist);
    hrefMock.mockReturnValue('http://localhost/somewhere/else');
    resolveLoad([
      { type: 'dashboard_by_uid', value: 'aaa', dashboards: [{ url: '/url/to/aaa' } as DashboardQueryResult] },
    ]);
    await promise;

    expect((srv as any).startUrl).toBe(initialUrl); // eslint-disable-line @typescript-eslint/no-explicit-any
    srv.stop();
  });

  it('should replace playlist start page in history when starting playlist', async () => {
    // Start at playlists page
    locationService.push('/playlists');

    // Navigate to playlist start page
    locationService.push('/playlists/play/foo');

    // Start the playlist
    await srv.start(mockPlaylist);

    // Get history entries via the underlying MemoryHistory (test-env only)
    const history = locationService.getHistory();
    const entries = (history as unknown as { base: { entries: Location[] } }).base.entries;

    // The current entry should be the first dashboard
    expect(entries[entries.length - 1].pathname).toBe('/url/to/aaa');

    // The previous entry should be the playlists page, not the start page
    expect(entries[entries.length - 2].pathname).toBe('/playlists');

    // Verify the start page (/playlists/play/foo) is not in history
    const hasStartPage = entries.some((entry: { pathname: string }) => entry.pathname === '/playlists/play/foo');
    expect(hasStartPage).toBe(false);
  });
});
