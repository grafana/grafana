import { lazy, Suspense, useId, useLayoutEffect, useMemo, useState } from 'react';

import { type NavModelItem } from '@grafana/data';
import { t } from '@grafana/i18n';
import { useFlagGrafanaNavigationAdminSubNav } from '@grafana/runtime/internal';
import { useGrafana } from 'app/core/context/GrafanaContext';
import { NavID } from 'app/core/navtree/constants';
import { isSettingsHubEnabled } from 'app/features/unified-settings/hub/enabled';

import { SectionNav } from './SectionNav';
import { SectionNavMenu } from './SectionNavMenu';
import { useSectionNav } from './useSectionNav';

// The search belongs to the settings hub, whose code stays out of the main bundle until the panel is shown.
// Only the search is lazy: the nav sits outside its Suspense boundaries, so nothing of it remounts (and no open
// menu closes) when the chunk arrives
const loadSearch = () => import('app/features/unified-settings/hub/SettingsSidebarSearch');
const SearchBox = lazy(() => loadSearch().then((module) => ({ default: module.SettingsSidebarSearchBox })));
const SearchResults = lazy(() => loadSearch().then((module) => ({ default: module.SettingsSidebarSearchResults })));

interface NavProps {
  label: string;
  groups: NavModelItem[];
  activeId?: string;
  rootUrl?: string;
  variant: 'full' | 'compact';
}

/**
 * The section nav with the settings search: the box above it, and the results in its place (full) or below the
 * dropdown (compact) while there is a query.
 */
function SearchableSectionNav({ variant, ...nav }: NavProps) {
  const id = useId();
  const [query, setQuery] = useState('');
  const search = { id, query, onQueryChange: setQuery };
  const box = (
    <Suspense fallback={null}>
      <SearchBox {...search} />
    </Suspense>
  );
  const results = (
    <Suspense fallback={null}>
      <SearchResults {...search} />
    </Suspense>
  );

  if (variant === 'compact') {
    return (
      <>
        {box}
        <SectionNavMenu {...nav} />
        {results}
      </>
    );
  }
  return (
    <SectionNav
      {...nav}
      header={
        <>
          {box}
          {results}
        </>
      }
      // Same test as the search's own isSidebarSearching, kept here so the nav does not wait for the chunk
      listHidden={query.trim().length > 0}
    />
  );
}

/**
 * Puts the nav of the section the page is in into the chrome's side panel, and
 * takes it out when the page is in none. Renders nothing itself.
 *
 * The only writer of the chrome's side panel, so sections cannot clear each
 * other's: every section is asked in turn and the first with a nav owns the
 * panel. To give another section a side nav, add it to `candidates`.
 */
export function SectionSidePanel() {
  const { chrome } = useGrafana();
  const { pageNav, sectionNav } = chrome.useState();
  const currentPage = pageNav ?? sectionNav.node;

  // Every hook runs on every render, in this order, so the list never changes under React
  const candidates = [
    {
      label: t('navigation.administration-section-nav.label', 'Administration'),
      model: useSectionNav(NavID.cfg, useFlagGrafanaNavigationAdminSubNav(), currentPage),
    },
  ];
  const owner = candidates.find((candidate) => candidate.model);
  const label = owner?.label;
  const model = owner?.model;

  const hasSearch = isSettingsHubEnabled();
  const sidePanel = useMemo(() => {
    if (!label || !model) {
      return undefined;
    }
    const nav = { label, groups: model.groups, activeId: model.activeId, rootUrl: model.rootUrl };
    return hasSearch
      ? {
          full: <SearchableSectionNav {...nav} variant="full" />,
          compact: <SearchableSectionNav {...nav} variant="compact" />,
        }
      : { full: <SectionNav {...nav} />, compact: <SectionNavMenu {...nav} /> };
  }, [label, model, hasSearch]);

  // A layout effect, so the panel is in place before the page paints, as with the page's own chrome update
  useLayoutEffect(() => {
    chrome.setSidePanel(sidePanel);
  }, [chrome, sidePanel]);

  useLayoutEffect(() => {
    return () => chrome.setSidePanel(undefined);
  }, [chrome]);

  return null;
}
