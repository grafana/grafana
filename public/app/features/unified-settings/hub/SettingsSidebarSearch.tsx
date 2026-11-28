import { css } from '@emotion/css';
import { type KeyboardEvent } from 'react';

import { type GrafanaTheme2 } from '@grafana/data';
import { t } from '@grafana/i18n';
import { locationService } from '@grafana/runtime';
import { FilterInput, Link, useStyles2 } from '@grafana/ui';
import { getFocusStyles } from '@grafana/ui/internal';

import { SETTINGS_HUB_ROOT } from '../types';

import { useSettingsSearch } from './useSettingsSearch';

/** Rows shown in the side panel; the rest are one click away in the overview */
export const SIDEBAR_RESULT_LIMIT = 10;

/**
 * The search is two pieces that share the query its host owns: the box, and the results with their live count.
 * The host places them around its navigation and hides the navigation while `isSidebarSearching`, so the
 * navigation never sits inside the lazily loaded search and nothing remounts when it arrives.
 */
export interface SidebarSearchProps {
  /** Prefix of the ids that link the box and the results, for the arrow keys between them */
  id: string;
  query: string;
  onQueryChange: (query: string) => void;
}

export const isSidebarSearching = (query: string) => query.trim().length > 0;

const inputId = (id: string) => `${id}-input`;
const resultsId = (id: string) => `${id}-results`;

const resultLinks = (id: string) =>
  Array.from(document.getElementById(resultsId(id))?.querySelectorAll<HTMLAnchorElement>('a') ?? []);

const overviewUrl = (query: string) => `${SETTINGS_HUB_ROOT}?q=${encodeURIComponent(query.trim())}`;

const escapeRegExp = (text: string) => text.replace(/[.*+?^${}()|[\]\\]/g, '\\$&');

function Highlighted({ text, query }: { text: string; query: string }) {
  const styles = useStyles2(getStyles);
  const terms = query.split(/\s+/).filter(Boolean).map(escapeRegExp);
  if (terms.length === 0) {
    return <>{text}</>;
  }
  // A split with a capturing group keeps the matches, at the odd positions
  return (
    <>
      {text.split(new RegExp(`(${terms.join('|')})`, 'i')).map((part, index) =>
        index % 2 === 1 ? (
          <mark key={index} className={styles.mark}>
            {part}
          </mark>
        ) : (
          part
        )
      )}
    </>
  );
}

/**
 * The search box at the top of the Administration side panel. Keyboard: arrow down enters the results, escape
 * clears, enter opens the overview with the query.
 */
export function SettingsSidebarSearchBox({ id, query, onQueryChange }: SidebarSearchProps) {
  const styles = useStyles2(getStyles);
  const searching = isSidebarSearching(query);

  const onKeyDown = (event: KeyboardEvent<HTMLInputElement>) => {
    if (event.key === 'Escape' && query) {
      event.preventDefault();
      onQueryChange('');
    } else if (event.key === 'Enter' && searching) {
      event.preventDefault();
      locationService.push(overviewUrl(query));
    } else if (event.key === 'ArrowDown' && searching) {
      event.preventDefault();
      resultLinks(id)[0]?.focus();
    }
  };

  return (
    <div className={styles.search}>
      <FilterInput
        id={inputId(id)}
        value={query}
        onChange={onQueryChange}
        escapeRegex={false}
        hideClearText
        placeholder={t('unified-settings.sidebar.search-placeholder', 'Search settings')}
        aria-label={t('unified-settings.sidebar.search-label', 'Search settings')}
        onKeyDown={onKeyDown}
      />
    </div>
  );
}

/**
 * The results of the side panel search, from the same index as the overview, and their count for screen readers.
 * Keyboard: arrows move along them, arrow up from the first and escape go back to the box.
 */
export function SettingsSidebarSearchResults({ id, query, onQueryChange }: SidebarSearchProps) {
  const styles = useStyles2(getStyles);
  const { results, indexing } = useSettingsSearch(query);
  const searching = isSidebarSearching(query);
  const shown = results.slice(0, SIDEBAR_RESULT_LIMIT);
  const clear = () => onQueryChange('');
  const box = () => document.getElementById(inputId(id));

  const onListKeyDown = (event: KeyboardEvent<HTMLElement>) => {
    const all = resultLinks(id);
    const at = all.findIndex((link) => link === document.activeElement);
    if (event.key === 'ArrowDown' && at < all.length - 1) {
      event.preventDefault();
      all[at + 1]?.focus();
    } else if (event.key === 'ArrowUp') {
      event.preventDefault();
      (at > 0 ? all[at - 1] : box())?.focus();
    } else if (event.key === 'Escape') {
      event.preventDefault();
      box()?.focus();
      clear();
    }
  };

  const status =
    !searching || indexing
      ? ''
      : t('unified-settings.sidebar.result-count', '', {
          count: results.length,
          defaultValue_one: '{{count}} result',
          defaultValue_other: '{{count}} results',
        });

  const resultList =
    shown.length === 0 ? (
      <p className={styles.empty}>
        {indexing
          ? t('unified-settings.sidebar.indexing', 'Searching all plugin settings')
          : t('unified-settings.sidebar.no-results', 'No settings match')}
      </p>
    ) : (
      // The wrapper only carries the arrow keys for the links inside it
      <div role="presentation" onKeyDown={onListKeyDown}>
        <ul
          id={resultsId(id)}
          className={styles.list}
          aria-label={t('unified-settings.sidebar.results-label', 'Search results')}
        >
          {shown.map((result) => (
            <li key={result.id}>
              <Link href={result.url} className={styles.result} onClick={clear}>
                <span className={styles.title}>
                  <span>
                    <Highlighted text={result.title} query={query} />
                  </span>
                  {result.kind === 'field' && (
                    <span className={styles.marker}>{t('unified-settings.sidebar.field-marker', 'Setting')}</span>
                  )}
                </span>
                <span className={styles.context}>{result.context}</span>
              </Link>
            </li>
          ))}
          {results.length > shown.length && (
            <li>
              <Link href={overviewUrl(query)} className={styles.result} onClick={clear}>
                {t('unified-settings.sidebar.see-all', '', {
                  count: results.length,
                  defaultValue_one: 'See all {{count}} result',
                  defaultValue_other: 'See all {{count}} results',
                })}
              </Link>
            </li>
          )}
        </ul>
      </div>
    );

  return (
    <>
      {/* Always rendered, so the count is announced as it changes */}
      <div role="status" className={styles.visuallyHidden}>
        {status}
      </div>
      {searching && resultList}
    </>
  );
}

const getStyles = (theme: GrafanaTheme2) => ({
  search: css({
    marginBottom: theme.spacing(2),
  }),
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
  list: css({
    listStyle: 'none',
    margin: 0,
    padding: 0,
  }),
  result: css({
    borderRadius: theme.shape.radius.default,
    color: theme.colors.text.primary,
    display: 'flex',
    flexDirection: 'column',
    gap: theme.spacing(0.25),
    padding: theme.spacing(0.75, 1),
    overflowWrap: 'anywhere',

    '&:hover': {
      background: theme.colors.action.hover,
      color: theme.colors.text.maxContrast,
    },

    '&:focus-visible': getFocusStyles(theme),
  }),
  title: css({
    alignItems: 'baseline',
    display: 'flex',
    gap: theme.spacing(1),
    justifyContent: 'space-between',
  }),
  mark: css({
    background: 'transparent',
    color: theme.colors.text.maxContrast,
    fontWeight: theme.typography.fontWeightBold,
  }),
  marker: css({
    ...theme.typography.bodySmall,
    border: `1px solid ${theme.colors.border.weak}`,
    borderRadius: theme.shape.radius.default,
    color: theme.colors.text.secondary,
    flexShrink: 0,
    padding: theme.spacing(0, 0.5),
  }),
  context: css({
    ...theme.typography.bodySmall,
    color: theme.colors.text.secondary,
  }),
  empty: css({
    color: theme.colors.text.secondary,
    margin: theme.spacing(1),
  }),
});
