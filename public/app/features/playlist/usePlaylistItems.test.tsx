import { renderHook, waitFor } from 'test/test-utils';

import { type DashboardQueryResult } from '../search/service/types';

import { type PlaylistItemUI } from './types';
import { usePlaylistItems } from './usePlaylistItems';
import { loadDashboards } from './utils';

jest.mock('./utils', () => ({
  ...jest.requireActual('./utils'),
  loadDashboards: jest.fn(),
}));

const loadDashboardsMock = jest.mocked(loadDashboards);

const withDashboard = (item: PlaylistItemUI, name: string): PlaylistItemUI => ({
  ...item,
  dashboards: [{ name } as DashboardQueryResult],
});

const a: PlaylistItemUI = { type: 'dashboard_by_uid', value: 'a' };
const b: PlaylistItemUI = { type: 'dashboard_by_uid', value: 'b' };

describe('usePlaylistItems', () => {
  beforeEach(() => {
    loadDashboardsMock.mockReset();
  });

  it('resolves dashboards by item, regardless of row order', async () => {
    loadDashboardsMock.mockResolvedValue([withDashboard(a, 'A'), withDashboard(b, 'B')]);

    const { result, rerender } = renderHook(({ items }) => usePlaylistItems(items), {
      initialProps: { items: [a, b] },
    });
    rerender({ items: [b, a] });

    await waitFor(() => expect(result.current['dashboard_by_uid/a']?.[0].name).toBe('A'));
    expect(result.current['dashboard_by_uid/b']?.[0].name).toBe('B');
  });

  it('only loads items it has not resolved yet', async () => {
    loadDashboardsMock.mockResolvedValueOnce([withDashboard(a, 'A')]).mockResolvedValueOnce([withDashboard(b, 'B')]);

    const { result, rerender } = renderHook(({ items }) => usePlaylistItems(items), {
      initialProps: { items: [a] },
    });
    await waitFor(() => expect(result.current['dashboard_by_uid/a']).toBeDefined());

    rerender({ items: [a, b] });
    await waitFor(() => expect(result.current['dashboard_by_uid/b']).toBeDefined());

    expect(loadDashboardsMock).toHaveBeenCalledTimes(2);
    expect(loadDashboardsMock).toHaveBeenLastCalledWith([b]);
  });
});
