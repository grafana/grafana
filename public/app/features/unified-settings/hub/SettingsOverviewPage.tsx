import { css } from '@emotion/css';
import { useEffect, useMemo, useState } from 'react';
import { useLocation } from 'react-router-dom-v5-compat';

import { type GrafanaTheme2 } from '@grafana/data';
import { t, Trans } from '@grafana/i18n';
import { locationService } from '@grafana/runtime';
import {
  Badge,
  Card,
  EmptyState,
  FilterInput,
  Icon,
  LoadingPlaceholder,
  Stack,
  TagList,
  Text,
  TextLink,
  useStyles2,
} from '@grafana/ui';
import { NavLandingPageCard } from 'app/core/components/NavLandingPage/NavLandingPageCard';
import { Page } from 'app/core/components/Page/Page';
import { findNavById, pluginPageId } from 'app/core/navtree/utils';
import { useSelector } from 'app/types/store';

import { SettingsBundleActions } from '../bundle';
import { type SettingsDestination } from '../types';

import { groupDestinations, destinationUrl } from './destinations';
import { HUB_OVERVIEW_NAV_ID, getGroupTitle } from './navNodes';
import { type CoreSettingsEntry, type SettingsSearchItem } from './searchIndex';
import { useSettingsSearch } from './useSettingsSearch';

/**
 * A text state that starts from a URL parameter and writes back to it without adding history entries, so a link
 * to the page can carry a query. A change of the parameter from outside (the side panel's search) replaces the text.
 */
function useQueryParamState(name: string): [string, (value: string) => void] {
  const { search } = useLocation();
  const fromUrl = new URLSearchParams(search).get(name) ?? '';
  const [value, setValue] = useState(fromUrl);
  const [seen, setSeen] = useState(fromUrl);
  if (fromUrl !== seen) {
    setSeen(fromUrl);
    setValue(fromUrl);
  }
  useEffect(() => {
    if (value !== fromUrl) {
      locationService.partial({ [name]: value || null }, true);
    }
  }, [name, value, fromUrl]);
  return [value, setValue];
}

export function SettingsOverviewPage() {
  const styles = useStyles2(getStyles);
  const [query, setQuery] = useQueryParamState('q');
  const { destinations, core, results, indexing } = useSettingsSearch(query);
  const searching = query.trim().length > 0;
  const groups = useMemo(() => groupDestinations(destinations), [destinations]);

  return (
    <Page
      navId="cfg"
      pageNav={{
        id: HUB_OVERVIEW_NAV_ID,
        text: t('unified-settings.overview.title', 'Settings'),
        subTitle: t(
          'unified-settings.overview.subtitle',
          'Find and manage settings for Grafana and the plugins installed on this stack'
        ),
        url: '/admin/plugin-settings',
      }}
      actions={<SettingsBundleActions />}
    >
      <Page.Contents>
        <Stack direction="column" gap={3}>
          <div className={styles.search}>
            <FilterInput
              autoFocus
              value={query}
              onChange={setQuery}
              escapeRegex={false}
              placeholder={t(
                'unified-settings.overview.search-placeholder',
                'Search settings, such as "token", "slack" or "retention"'
              )}
              aria-label={t('unified-settings.overview.search-label', 'Search settings')}
            />
          </div>

          <div role="status" className={styles.visuallyHidden}>
            {searching && !indexing
              ? t('unified-settings.overview.result-count', '', {
                  count: results.length,
                  defaultValue_one: '{{count}} result',
                  defaultValue_other: '{{count}} results',
                })
              : ''}
          </div>
          {searching ? (
            <SearchResults results={results} query={query} indexing={indexing} onTagClick={setQuery} />
          ) : (
            <Stack direction="column" gap={4}>
              {groups.map((group) => (
                <section key={group.id} aria-labelledby={`settings-group-${group.id}`}>
                  <Text element="h2" variant="h4" id={`settings-group-${group.id}`}>
                    {getGroupTitle(group.id)}
                  </Text>
                  <div className={styles.grid}>
                    {group.destinations.map((destination) => (
                      <DestinationCard key={destination.id} destination={destination} />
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

export function DestinationCard({ destination }: { destination: SettingsDestination }) {
  const styles = useStyles2(getStyles);
  const appName = useSelector((state) => findNavById(state.navBarTree, pluginPageId(destination.pluginId))?.text);
  const pluginName = destination.pluginName ?? appName ?? destination.pluginId;
  // A page named like its plugin needs no second line saying so
  const showPlugin = pluginName.toLowerCase() !== destination.title.toLowerCase();
  const meta = destination.sectionTitle ? `${pluginName} · ${destination.sectionTitle}` : pluginName;

  return (
    <Card noMargin className={styles.card} href={destinationUrl(destination)}>
      <Card.Heading>{destination.title}</Card.Heading>
      {(showPlugin || destination.sectionTitle) && <Card.Meta>{[meta]}</Card.Meta>}
      <Card.Description className={styles.description}>{destination.description}</Card.Description>
    </Card>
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

function SearchResults({
  results,
  query,
  indexing,
  onTagClick,
}: {
  results: SettingsSearchItem[];
  query: string;
  indexing: boolean;
  onTagClick: (tag: string) => void;
}) {
  const styles = useStyles2(getStyles);

  if (results.length === 0 && indexing) {
    return <LoadingPlaceholder text={t('unified-settings.overview.indexing', 'Searching all plugin settings')} />;
  }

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
            {result.tags && (
              <TagList
                tags={result.tags}
                onClick={onTagClick}
                className={styles.tags}
                getAriaLabel={(tag) =>
                  t('unified-settings.overview.tag-search', 'Search for {{tag}}', {
                    tag,
                    interpolation: { escapeValue: false },
                  })
                }
              />
            )}
          </div>
        </li>
      ))}
    </ul>
  );
}

const getStyles = (theme: GrafanaTheme2) => ({
  search: css({ maxWidth: theme.spacing(80) }),
  visuallyHidden: css({
    position: 'absolute',
    width: 1,
    height: 1,
    margin: -1,
    padding: 0,
    overflow: 'hidden',
    clip: 'rect(0, 0, 0, 0)',
    whiteSpace: 'nowrap',
    border: 0,
  }),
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
  card: css({ gridTemplateRows: 'auto auto 1fr', overflowWrap: 'anywhere' }),
  // Descriptions of plugins can be long: three lines, then an ellipsis
  description: css({
    WebkitLineClamp: 3,
    WebkitBoxOrient: 'vertical',
    display: '-webkit-box',
    overflow: 'hidden',
  }),
  resultBody: css({
    display: 'flex',
    flexDirection: 'column',
    gap: theme.spacing(0.25),
    minWidth: 0,
    overflowWrap: 'anywhere',
  }),
  tags: css({ justifyContent: 'flex-start', marginTop: theme.spacing(0.5) }),
});
