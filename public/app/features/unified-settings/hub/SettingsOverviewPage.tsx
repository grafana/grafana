import { css } from '@emotion/css';
import { useMemo, useState } from 'react';

import { type GrafanaTheme2, type NavModelItem } from '@grafana/data';
import { t, Trans } from '@grafana/i18n';
import { Badge, EmptyState, FilterInput, Icon, Stack, Text, TextLink, useStyles2 } from '@grafana/ui';
import { NavLandingPageCard } from 'app/core/components/NavLandingPage/NavLandingPageCard';
import { Page } from 'app/core/components/Page/Page';
import { NavID } from 'app/core/navtree/constants';
import { useSelector } from 'app/types/store';

import { groupDestinations, destinationUrl } from './destinations';
import { HUB_NAV_PREFIX, HUB_OVERVIEW_NAV_ID, getGroupTitle } from './navNodes';
import { type CoreSettingsEntry, type SettingsSearchItem, buildSearchIndex, searchSettings } from './searchIndex';
import { useSettingsDestinations } from './useSettingsDestinations';

/** Administration's own destinations, as the section nav lists them, so that search covers core too */
function coreEntries(adminTree: NavModelItem | undefined): CoreSettingsEntry[] {
  const entries: CoreSettingsEntry[] = [];
  for (const group of adminTree?.children ?? []) {
    if (group.isCreateAction || group.id?.startsWith(HUB_NAV_PREFIX)) {
      continue;
    }
    for (const child of group.children ?? []) {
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

export function SettingsOverviewPage() {
  const styles = useStyles2(getStyles);
  const { loading, destinations, schemas } = useSettingsDestinations();
  const adminTree = useSelector((state) => state.navBarTree.find((item) => item.id === NavID.cfg));
  const [query, setQuery] = useState('');

  const core = useMemo(() => coreEntries(adminTree), [adminTree]);
  const index = useMemo(() => buildSearchIndex(core, destinations, schemas), [core, destinations, schemas]);
  const results = useMemo(() => searchSettings(index, query), [index, query]);
  const groups = useMemo(() => groupDestinations(destinations), [destinations]);
  const searching = query.trim().length > 0;

  return (
    <Page
      navId="cfg"
      pageNav={{
        id: HUB_OVERVIEW_NAV_ID,
        text: t('unified-settings.overview.title', 'Search settings'),
        subTitle: t(
          'unified-settings.overview.subtitle',
          'Find and manage settings for Grafana and the plugins installed on this stack'
        ),
        url: '/admin/plugin-settings',
      }}
    >
      <Page.Contents isLoading={loading && destinations.length === 0}>
        <Stack direction="column" gap={3}>
          <div className={styles.search}>
            <FilterInput
              autoFocus
              value={query}
              onChange={setQuery}
              placeholder={t(
                'unified-settings.overview.search-placeholder',
                'Search settings, such as "token", "slack" or "retention"'
              )}
              aria-label={t('unified-settings.overview.search-label', 'Search settings')}
            />
          </div>

          {searching ? (
            <SearchResults results={results} query={query} />
          ) : (
            <Stack direction="column" gap={4}>
              {groups.map((group) => (
                <section key={group.id} aria-labelledby={`settings-group-${group.id}`}>
                  <Text element="h2" variant="h4" id={`settings-group-${group.id}`}>
                    {getGroupTitle(group.id)}
                  </Text>
                  <div className={styles.grid}>
                    {group.destinations.map((destination) => (
                      <NavLandingPageCard
                        key={destination.id}
                        text={destination.title}
                        description={destination.description}
                        url={destinationUrl(destination)}
                      />
                    ))}
                  </div>
                </section>
              ))}
              <CoreSettings entries={core} />
            </Stack>
          )}
        </Stack>
      </Page.Contents>
    </Page>
  );
}

function CoreSettings({ entries }: { entries: CoreSettingsEntry[] }) {
  const styles = useStyles2(getStyles);
  const bySection = useMemo(() => {
    const sections = new Map<string, CoreSettingsEntry[]>();
    entries.forEach((entry) => sections.set(entry.section, [...(sections.get(entry.section) ?? []), entry]));
    return [...sections.entries()];
  }, [entries]);

  return (
    <>
      {bySection.map(([section, items]) => (
        <section key={section} aria-label={section}>
          <Text element="h2" variant="h4">
            {section}
          </Text>
          <div className={styles.grid}>
            {items.map((entry) => (
              <NavLandingPageCard key={entry.id} text={entry.title} description={entry.description} url={entry.url} />
            ))}
          </div>
        </section>
      ))}
    </>
  );
}

function SearchResults({ results, query }: { results: SettingsSearchItem[]; query: string }) {
  const styles = useStyles2(getStyles);

  if (results.length === 0) {
    return (
      <EmptyState
        variant="not-found"
        message={t('unified-settings.overview.no-results', 'No settings match "{{query}}"', { query })}
      >
        <Trans i18nKey="unified-settings.overview.no-results-hint">
          Try a shorter term, or browse the groups by clearing the search.
        </Trans>
      </EmptyState>
    );
  }

  return (
    <ul className={styles.results} aria-label={t('unified-settings.overview.results-label', 'Search results')}>
      {results.map((result) => (
        <li key={result.id} className={styles.result}>
          <Icon
            name={result.kind === 'field' ? 'sliders-v-alt' : (result.icon ?? 'cog')}
            className={styles.resultIcon}
          />
          <div className={styles.resultBody}>
            <Stack gap={1} alignItems="center">
              <TextLink href={result.url} inline={false}>
                {result.title}
              </TextLink>
              {result.kind === 'field' && (
                <Badge color="darkgrey" text={t('unified-settings.overview.field-badge', 'Setting')} />
              )}
            </Stack>
            <Text color="secondary" variant="bodySmall">
              {result.context}
            </Text>
            {result.description && <Text variant="bodySmall">{result.description}</Text>}
          </div>
        </li>
      ))}
    </ul>
  );
}

const getStyles = (theme: GrafanaTheme2) => ({
  search: css({ maxWidth: theme.spacing(80) }),
  grid: css({
    display: 'grid',
    gap: theme.spacing(2),
    gridTemplateColumns: 'repeat(auto-fill, minmax(300px, 1fr))',
    marginTop: theme.spacing(2),
  }),
  results: css({ listStyle: 'none', margin: 0, padding: 0, maxWidth: theme.spacing(100) }),
  result: css({
    display: 'flex',
    gap: theme.spacing(1.5),
    padding: theme.spacing(1.5, 0),
    borderBottom: `1px solid ${theme.colors.border.weak}`,
  }),
  resultIcon: css({ marginTop: theme.spacing(0.5), color: theme.colors.text.secondary }),
  resultBody: css({ display: 'flex', flexDirection: 'column', gap: theme.spacing(0.25) }),
});
