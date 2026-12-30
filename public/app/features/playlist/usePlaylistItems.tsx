import { useMemo, useState } from 'react';
import { useAsync } from 'react-use';

import { type PlaylistSpec } from '../../api/clients/playlist/v1';
import { type DashboardQueryResult } from '../search/service/types';

import { loadDashboards } from './utils';

type PlaylistItem = PlaylistSpec['items'][number];

export const itemKey = (item: PlaylistItem) => `${item.type}/${item.value}`;

/** Resolves the dashboards behind each playlist item, keyed by `itemKey`. Items resolve once, whatever the row order. */
export function usePlaylistItems(items: PlaylistItem[]) {
  const [dashboards, setDashboards] = useState<Record<string, DashboardQueryResult[]>>({});

  const unresolved = useMemo(() => items.filter((item) => !dashboards[itemKey(item)]), [items, dashboards]);

  useAsync(async () => {
    if (!unresolved.length) {
      return;
    }
    const loaded = await loadDashboards(unresolved);
    setDashboards((current) => ({
      ...current,
      ...Object.fromEntries(loaded.map((item) => [itemKey(item), item.dashboards ?? []])),
    }));
  }, [unresolved]);

  return dashboards;
}
