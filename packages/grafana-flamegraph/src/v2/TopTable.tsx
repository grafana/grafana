import { css, cx } from '@emotion/css';
import { useCallback } from 'react';

import { escapeStringForRegex } from '@grafana/data';

import FlameGraphTopTableContainer from '../TopTable/FlameGraphTopTableContainer';
import { type ColorScheme, type ColorSchemeDiff } from '../types';

import { ThemeBridge } from './core/ThemeBridge';
import { useResolvedNavigation } from './core/navigation';
import { defaultColorScheme } from './core/profile';
import { type TableNGFlags, type VisualizationProps } from './core/types';

export interface TopTableProps extends VisualizationProps {
  /** Color scheme for the self/total color bars. The table has no built-in toggle, so this is an input only. */
  colorScheme?: ColorScheme | ColorSchemeDiff;
  tableNG?: TableNGFlags;
}

const styles = css({ width: '100%', height: '100%', minWidth: 0, overflow: 'hidden' });

export function TopTable(props: TopTableProps) {
  const { profile, navigation, onInteraction, theme, className, colorScheme, tableNG } = props;
  const data = profile.container;
  const nav = useResolvedNavigation(profile, navigation);
  const scheme = colorScheme ?? defaultColorScheme(data);

  const onSymbolClick = useCallback(
    (symbol: string) => {
      const anchored = `^${escapeStringForRegex(symbol)}$`;
      nav.setSearch(nav.search === anchored ? '' : anchored);
      onInteraction?.({ type: 'symbolSelected', view: 'topTable', label: symbol });
    },
    [nav, onInteraction]
  );

  const onSearch = useCallback(
    (str: string) => {
      nav.setSearch(str ? `^${escapeStringForRegex(str)}$` : '');
    },
    [nav]
  );

  const onSandwich = useCallback(
    (label?: string) => {
      nav.setSandwich(label);
      if (label) {
        onInteraction?.({ type: 'sandwichOpened', label });
      }
    },
    [nav, onInteraction]
  );

  const onTableSort = useCallback(
    (sort: string) => {
      onInteraction?.({ type: 'sortChanged', view: 'topTable', sort });
    },
    [onInteraction]
  );

  return (
    <ThemeBridge theme={theme}>
      <div className={cx(styles, className)}>
        <FlameGraphTopTableContainer
          data={data}
          onSymbolClick={onSymbolClick}
          search={nav.search}
          matchedLabels={nav.matches}
          sandwichItem={nav.sandwich}
          onSearch={onSearch}
          onSandwich={onSandwich}
          onTableSort={onTableSort}
          colorScheme={scheme}
          useTableNG={true}
          tableRefreshEnabled={tableNG?.refresh}
          contentAwareWidthsEnabled={tableNG?.autoColumnWidths}
        />
      </div>
    </ThemeBridge>
  );
}
