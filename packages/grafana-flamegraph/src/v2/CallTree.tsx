import { css, cx } from '@emotion/css';
import { useCallback } from 'react';

import { escapeStringForRegex } from '@grafana/data';

import FlameGraphCallTreeContainer from '../CallTree/FlameGraphCallTreeContainer';
import { PaneView, ViewMode } from '../types';

import { ThemeBridge } from './core/ThemeBridge';
import { useResolvedNavigation } from './core/navigation';
import { type ContextMenuExtension, type VisualizationProps } from './core/types';

export interface CallTreeProps extends VisualizationProps {
  contextMenuExtensions?: ContextMenuExtension;
}

const styles = css({ width: '100%', height: '100%', minWidth: 0, overflow: 'hidden' });

export function CallTree(props: CallTreeProps) {
  const { profile, navigation, onInteraction, theme, className, contextMenuExtensions } = props;
  const data = profile.container;
  const nav = useResolvedNavigation(profile, navigation);

  const onSymbolClick = useCallback(
    (symbol: string) => {
      onInteraction?.({ type: 'symbolSelected', view: 'callTree', label: symbol });
    },
    [onInteraction]
  );

  const onSearch = useCallback(
    (symbol: string) => {
      const anchored = `^${escapeStringForRegex(symbol)}$`;
      nav.setSearch(nav.search === anchored ? '' : anchored);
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

  const setFocusedItemIndexes = useCallback(
    (indexes: number[] | undefined) => {
      if (!indexes || indexes.length === 0) {
        nav.setFocus(undefined);
        onInteraction?.({ type: 'focusChanged', label: undefined });
        return;
      }
      const label = data.getLabel(indexes[0]);
      nav.setFocus({ itemIndexes: indexes, label });
      onInteraction?.({ type: 'focusChanged', label });
    },
    [nav, data, onInteraction]
  );

  const onTableSort = useCallback(
    (sort: string) => {
      onInteraction?.({ type: 'sortChanged', view: 'callTree', sort });
    },
    [onInteraction]
  );

  return (
    <ThemeBridge theme={theme}>
      <div className={cx(styles, className)}>
        <FlameGraphCallTreeContainer
          data={data}
          onSymbolClick={onSymbolClick}
          sandwichItem={nav.sandwich}
          onSandwich={onSandwich}
          onTableSort={onTableSort}
          search={nav.search}
          onSearch={onSearch}
          focusedItemIndexes={nav.focus?.itemIndexes}
          setFocusedItemIndexes={setFocusedItemIndexes}
          getExtraContextMenuButtons={contextMenuExtensions}
          viewMode={ViewMode.Single}
          paneView={PaneView.CallTree}
        />
      </div>
    </ThemeBridge>
  );
}
