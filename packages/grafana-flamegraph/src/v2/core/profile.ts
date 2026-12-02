import { useMemo } from 'react';

import { createTheme, type DataFrame, type GrafanaTheme2 } from '@grafana/data';
import { useTheme2 } from '@grafana/ui';

import { type CollapsedMap, FlameGraphDataContainer } from '../../FlameGraph/dataTransform';
import { ColorScheme, ColorSchemeDiff } from '../../types';

export interface ProfileOptions {
  /** Collapse runs of equal-value single-child frames into one row. Default: true. */
  collapsing?: boolean;
  /** Threshold used when collapsing. Default: engine default. */
  collapsingThreshold?: number;
}

/**
 * Immutable profile model built once and shared by reference across every visualization. The `container` field is an
 * internal handle to the rendering engine and is not part of the stable public surface.
 */
export interface Profile {
  readonly isDiff: boolean;
  readonly unit: string;
  readonly totalValue: number;
  getUniqueLabels(): readonly string[];
  /** The default collapsed-group map, for seeding host-controlled collapse state. */
  getCollapsedMap(): CollapsedMap;
  readonly container: FlameGraphDataContainer;
}

export function createProfile(data: DataFrame, options: ProfileOptions = {}, theme?: GrafanaTheme2): Profile {
  const container = new FlameGraphDataContainer(
    data,
    { collapsing: options.collapsing ?? true, collapsingThreshold: options.collapsingThreshold },
    theme ?? createTheme()
  );

  const levels = container.getLevels();
  const totalValue = levels.length ? levels[0][0].value : 0;

  return {
    container,
    isDiff: container.isDiffFlamegraph(),
    unit: container.getUnitTitle(),
    totalValue,
    getUniqueLabels: () => container.getUniqueLabels(),
    getCollapsedMap: () => container.getCollapsedMap(),
  };
}

/**
 * Build and memoize a Profile from a DataFrame, reading the theme from context. Returns undefined when there is no
 * data or the data frame is missing required fields.
 */
export function useProfile(data: DataFrame | undefined, options: ProfileOptions = {}): Profile | undefined {
  const theme = useTheme2();
  const { collapsing = true, collapsingThreshold } = options;

  return useMemo(() => {
    if (!data) {
      return undefined;
    }

    try {
      return createProfile(data, { collapsing, collapsingThreshold }, theme);
    } catch {
      return undefined;
    }
  }, [data, theme, collapsing, collapsingThreshold]);
}

export function defaultColorScheme(container: FlameGraphDataContainer): ColorScheme | ColorSchemeDiff {
  return container.isDiffFlamegraph() ? ColorSchemeDiff.Default : ColorScheme.PackageBased;
}
