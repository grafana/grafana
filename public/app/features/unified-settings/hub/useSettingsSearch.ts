import { useMemo } from 'react';
import { useAsync } from 'react-use';

import { type NavModelItem } from '@grafana/data';
import { loadAllSettingsSchemas } from '@grafana/runtime/internal';
import { NavID } from 'app/core/navtree/constants';
import { findNavById, pluginPageId } from 'app/core/navtree/utils';
import { useSelector } from 'app/types/store';

import { type SettingsDestination } from '../types';

import { DATA_SOURCES_NAV_ID } from './dataSourcesNav';
import { HUB_NAV_PREFIX } from './navNodes';
import { type CoreSettingsEntry, type SettingsSearchItem, buildSearchIndex, searchSettings } from './searchIndex';
import { useSettingsDestinations } from './useSettingsDestinations';

/** Administration's own destinations, as the section nav lists them, so that search covers core too */
export function coreEntries(adminTree: NavModelItem | undefined): CoreSettingsEntry[] {
  const entries: CoreSettingsEntry[] = [];
  for (const group of adminTree?.children ?? []) {
    if (group.isCreateAction || group.id?.startsWith(HUB_NAV_PREFIX)) {
      continue;
    }
    for (const child of group.children ?? []) {
      // Core's own container of pages: one card for the whole of it, leading to the list
      if (child.id === DATA_SOURCES_NAV_ID && firstUrl(child)) {
        entries.push({
          id: 'data-sources',
          title: child.text,
          section: group.text,
          url: firstUrl(child) ?? '',
          icon: child.icon,
        });
        continue;
      }
      if (child.isCreateAction || !child.url || !child.id || child.id.startsWith(HUB_NAV_PREFIX)) {
        continue;
      }
      entries.push({
        id: child.id,
        title: child.text,
        description: child.subTitle,
        section: group.text,
        url: child.url,
        icon: child.icon,
      });
    }
  }
  return entries;
}

/** The pages of a container, whether listed directly or under its section headings */
function pagesOf(container: NavModelItem | undefined): NavModelItem[] {
  return (container?.children ?? []).flatMap((child) => (child.url ? [child] : (child.children ?? [])));
}

function firstUrl(container: NavModelItem): string | undefined {
  return pagesOf(container).find((page) => page.url)?.url;
}

/** One entry per data source the nav lists, so that search finds them by name and by kind */
export function dataSourceEntries(adminTree: NavModelItem | undefined): CoreSettingsEntry[] {
  const container = adminTree?.children
    ?.flatMap((group) => group.children ?? [])
    .find((child) => child.id === DATA_SOURCES_NAV_ID);
  return pagesOf(container)
    .filter((page) => page.url && page.id !== `${DATA_SOURCES_NAV_ID}/list` && page.id !== `${DATA_SOURCES_NAV_ID}/new`)
    .map(
      (page): CoreSettingsEntry => ({
        id: page.id ?? page.url ?? page.text,
        title: page.text,
        section: [container?.text, page.subTitle].filter(Boolean).join(' · '),
        url: page.url ?? '',
        icon: 'database',
      })
    );
}

interface SettingsSearch {
  destinations: SettingsDestination[];
  core: CoreSettingsEntry[];
  results: SettingsSearchItem[];
  /** The plugin schemas that field search needs are still being requested */
  indexing: boolean;
}

/**
 * What the overview and the side panel search: Administration's own pages, the hub's destinations and the fields
 * of every plugin schema. The schemas load on the first non-empty query and not before.
 */
export function useSettingsSearch(query: string): SettingsSearch {
  const destinations = useSettingsDestinations();
  const navTree = useSelector((state) => state.navBarTree);
  const adminTree = navTree.find((item) => item.id === NavID.cfg);
  const core = useMemo(() => coreEntries(adminTree), [adminTree]);
  // Manifest entries do not name their plugin: their tag falls back to the app's nav entry, like the overview's cards
  const named = useMemo(
    () =>
      destinations.map((destination) =>
        destination.pluginName
          ? destination
          : {
              ...destination,
              pluginName: findNavById(navTree, pluginPageId(destination.pluginId))?.text ?? destination.pluginId,
            }
      ),
    [destinations, navTree]
  );
  const searching = query.trim().length > 0;
  // A failed list costs search its field entries only; the loader does not cache failures, so the next search retries
  const schemas = useAsync(async () => (searching ? (await loadAllSettingsSchemas()).items : []), [searching]);
  const dataSources = useMemo(() => dataSourceEntries(adminTree), [adminTree]);
  const index = useMemo(
    () => buildSearchIndex([...core, ...dataSources], named, schemas.value ?? []),
    [core, dataSources, named, schemas.value]
  );
  const results = useMemo(() => searchSettings(index, query), [index, query]);
  return { destinations, core, results, indexing: searching && schemas.loading };
}
