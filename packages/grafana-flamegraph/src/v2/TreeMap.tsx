import { css, cx } from '@emotion/css';
import { useCallback, useMemo } from 'react';

import { type GrafanaTheme2 } from '@grafana/data';
import { Icon, useStyles2 } from '@grafana/ui';

import { type LevelItem } from '../FlameGraph/dataTransform';
import { useColorScheme } from '../hooks';
import { type ColorScheme, type ColorSchemeDiff } from '../types';

import { ThemeBridge } from './core/ThemeBridge';
import { type Focus, useResolvedNavigation } from './core/navigation';
import { type VisualizationProps } from './core/types';
import { ColorSchemeButton } from './viz/flamegraph/ColorSchemeButton';
import { functionName } from './viz/flamegraph/render';
import { TreeMapCanvas } from './viz/treemap/TreeMapCanvas';

export interface TreeMapProps extends VisualizationProps {
  colorScheme?: ColorScheme | ColorSchemeDiff;
  onColorSchemeChange?: (scheme: ColorScheme | ColorSchemeDiff) => void;
  /** Render the toolbar controls (color scheme). The breadcrumb navigation is always shown. Default true. */
  controls?: boolean;
}

export function TreeMap(props: TreeMapProps) {
  const {
    profile,
    navigation,
    onInteraction,
    theme,
    className,
    controls = true,
    colorScheme: colorSchemeProp,
    onColorSchemeChange,
  } = props;
  const data = profile.container;
  const nav = useResolvedNavigation(profile, navigation);
  const styles = useStyles2(getStyles);

  const [autoScheme, setAutoScheme] = useColorScheme(data);
  const colorScheme = colorSchemeProp ?? autoScheme;
  const applyColorScheme = useCallback(
    (next: ColorScheme | ColorSchemeDiff) => {
      onColorSchemeChange?.(next);
      if (colorSchemeProp === undefined) {
        setAutoScheme(next);
      }
      onInteraction?.({ type: 'colorSchemeChanged', scheme: next });
    },
    [colorSchemeProp, onColorSchemeChange, setAutoScheme, onInteraction]
  );

  const levels = data.getLevels();
  const profileRoot = levels.length ? levels[0][0] : undefined;
  const drillRoot = useMemo(() => findItem(data.getLevels(), nav.focus) ?? profileRoot, [data, nav.focus, profileRoot]);
  const trail = useMemo(() => (drillRoot ? pathToRoot(drillRoot) : []), [drillRoot]);

  const drillTo = useCallback(
    (item: LevelItem | undefined) => {
      if (!item || item === profileRoot) {
        nav.setFocus(undefined);
        onInteraction?.({ type: 'focusChanged', label: undefined });
        return;
      }
      const label = data.getLabel(item.itemIndexes[0]);
      nav.setFocus({ itemIndexes: item.itemIndexes, label });
      onInteraction?.({ type: 'focusChanged', label });
    },
    [nav, data, profileRoot, onInteraction]
  );

  if (!drillRoot) {
    return null;
  }

  return (
    <ThemeBridge theme={theme}>
      <div className={cx(styles.wrapper, className)}>
        <div className={styles.toolbar}>
          <nav className={styles.breadcrumbs} aria-label="Tree map path">
            {trail.map((item, i) => {
              const isLast = i === trail.length - 1;
              const full = data.getLabel(item.itemIndexes[0]);
              const label = i === 0 ? full || 'root' : functionName(full);
              return (
                <span key={`${i}-${item.itemIndexes[0]}`} className={styles.crumb}>
                  {i > 0 && <Icon name="angle-right" size="sm" className={styles.separator} />}
                  <button
                    type="button"
                    className={cx(styles.crumbButton, isLast && styles.crumbCurrent)}
                    disabled={isLast}
                    onClick={() => drillTo(item)}
                    title={full}
                  >
                    {label}
                  </button>
                </span>
              );
            })}
          </nav>
          {controls && (
            <div className={styles.controls}>
              <ColorSchemeButton value={colorScheme} onChange={applyColorScheme} isDiffMode={data.isDiffFlamegraph()} />
            </div>
          )}
        </div>
        <div className={styles.canvasArea}>
          <TreeMapCanvas
            data={data}
            root={drillRoot}
            colorScheme={colorScheme}
            matchedLabels={nav.matches}
            onItemClick={drillTo}
          />
        </div>
      </div>
    </ThemeBridge>
  );
}

function sameIndexes(a: number[], b: number[]): boolean {
  return a.length === b.length && a.every((value, index) => value === b[index]);
}

function findItem(levels: LevelItem[][], focus: Focus | undefined): LevelItem | undefined {
  if (!focus) {
    return undefined;
  }
  for (const level of levels) {
    for (const item of level) {
      if (sameIndexes(item.itemIndexes, focus.itemIndexes)) {
        return item;
      }
    }
  }
  return undefined;
}

function pathToRoot(item: LevelItem): LevelItem[] {
  const path = [item];
  let current = item;
  while (current.parents && current.parents.length) {
    current = current.parents[0];
    path.push(current);
  }
  return path.reverse();
}

function getStyles(theme: GrafanaTheme2) {
  return {
    wrapper: css({
      display: 'flex',
      flexDirection: 'column',
      width: '100%',
      height: '100%',
      minWidth: 0,
      minHeight: 0,
      overflow: 'hidden',
      backgroundColor: theme.colors.background.secondary,
      borderRadius: theme.shape.radius.default,
    }),
    toolbar: css({
      display: 'flex',
      alignItems: 'center',
      justifyContent: 'space-between',
      gap: theme.spacing(1),
      padding: theme.spacing(0.5, 1),
      borderBottom: `1px solid ${theme.colors.border.weak}`,
      minHeight: 0,
    }),
    breadcrumbs: css({
      display: 'flex',
      alignItems: 'center',
      minWidth: 0,
      overflowX: 'auto',
      whiteSpace: 'nowrap',
    }),
    crumb: css({
      display: 'inline-flex',
      alignItems: 'center',
    }),
    separator: css({
      color: theme.colors.text.secondary,
      margin: theme.spacing(0, 0.25),
    }),
    crumbButton: css({
      background: 'none',
      border: 'none',
      padding: theme.spacing(0, 0.5),
      color: theme.colors.text.link,
      cursor: 'pointer',
      fontFamily: theme.typography.fontFamilyMonospace,
      fontSize: theme.typography.bodySmall.fontSize,
      maxWidth: '220px',
      overflow: 'hidden',
      textOverflow: 'ellipsis',
      whiteSpace: 'nowrap',
      '&:hover': {
        textDecoration: 'underline',
      },
    }),
    crumbCurrent: css({
      color: theme.colors.text.primary,
      fontWeight: theme.typography.fontWeightMedium,
      cursor: 'default',
      '&:hover': {
        textDecoration: 'none',
      },
    }),
    controls: css({
      display: 'flex',
      alignItems: 'center',
      flexShrink: 0,
    }),
    canvasArea: css({
      flex: '1 1 0',
      minWidth: 0,
      minHeight: 0,
      position: 'relative',
    }),
  };
}
