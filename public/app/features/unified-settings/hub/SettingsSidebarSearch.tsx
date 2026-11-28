import { css } from '@emotion/css';
import { type KeyboardEvent, type ReactNode, useRef, useState } from 'react';

import { type GrafanaTheme2 } from '@grafana/data';
import { t } from '@grafana/i18n';
import { locationService } from '@grafana/runtime';
import { FilterInput, Link, useStyles2 } from '@grafana/ui';
import { getFocusStyles } from '@grafana/ui/internal';

import { SETTINGS_HUB_ROOT } from '../types';

import { useSettingsSearch } from './useSettingsSearch';

/** Rows shown in the side panel; the rest are one click away in the overview */
export const SIDEBAR_RESULT_LIMIT = 10;

interface Props {
  /** The navigation the search sits above. In the full variant, results take its place while there is a query */
  children: ReactNode;
  /** `compact`: the navigation is a dropdown, so results go below it instead of replacing it */
  variant?: 'full' | 'compact';
}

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
 * The search box at the top of the Administration side panel. Results come from the same index as the overview.
 * Keyboard: arrow down from the box enters the results, arrow up from the first leaves them, escape clears,
 * enter opens the overview with the query.
 */
export function SettingsSidebarSearch({ children, variant = 'full' }: Props) {
  const styles = useStyles2(getStyles);
  const [query, setQuery] = useState('');
  const { results, indexing } = useSettingsSearch(query);
  const input = useRef<HTMLInputElement>(null);
  const list = useRef<HTMLUListElement>(null);
  const searching = query.trim().length > 0;
  const shown = results.slice(0, SIDEBAR_RESULT_LIMIT);

  const links = () => Array.from(list.current?.querySelectorAll<HTMLAnchorElement>('a') ?? []);
  const clear = () => setQuery('');

  const onInputKeyDown = (event: KeyboardEvent<HTMLInputElement>) => {
    if (event.key === 'Escape' && query) {
      event.preventDefault();
      clear();
    } else if (event.key === 'Enter' && searching) {
      event.preventDefault();
      locationService.push(overviewUrl(query));
    } else if (event.key === 'ArrowDown' && searching) {
      event.preventDefault();
      links()[0]?.focus();
    }
  };

  const onListKeyDown = (event: KeyboardEvent<HTMLElement>) => {
    const all = links();
    const at = all.findIndex((link) => link === document.activeElement);
    if (event.key === 'ArrowDown' && at < all.length - 1) {
      event.preventDefault();
      all[at + 1]?.focus();
    } else if (event.key === 'ArrowUp') {
      event.preventDefault();
      (at > 0 ? all[at - 1] : input.current)?.focus();
    } else if (event.key === 'Escape') {
      event.preventDefault();
      input.current?.focus();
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

  const resultList = (
    <>
      {shown.length === 0 ? (
        <p className={styles.empty}>
          {indexing
            ? t('unified-settings.sidebar.indexing', 'Searching all plugin settings')
            : t('unified-settings.sidebar.no-results', 'No settings match')}
        </p>
      ) : (
        // The wrapper only carries the arrow keys for the links inside it
        <div role="presentation" onKeyDown={onListKeyDown}>
          <ul
            ref={list}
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
      )}
    </>
  );

  return (
    <>
      <div className={styles.search}>
        <FilterInput
          ref={input}
          value={query}
          onChange={setQuery}
          escapeRegex={false}
          hideClearText
          placeholder={t('unified-settings.sidebar.search-placeholder', 'Search settings')}
          aria-label={t('unified-settings.sidebar.search-label', 'Search settings')}
          onKeyDown={onInputKeyDown}
        />
        <div role="status" className={styles.visuallyHidden}>
          {status}
        </div>
      </div>
      {variant === 'compact' && children}
      {searching ? resultList : variant === 'full' && children}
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
