import { css, cx } from '@emotion/css';
import { memo, type MouseEventHandler, type ReactNode, useCallback, useState } from 'react';

import { colorManipulator, type DisplayValue, type GrafanaTheme2 } from '@grafana/data';
import { clearButtonStyles, Stack, useStyles2, useTheme2 } from '@grafana/ui';

import { type StatColors } from '../color/statColors';
import { type StatLayoutFormat, type StatSize } from '../types';

import { getTypeSpec, type StatTypeSpec } from './typeSpec';

export interface StatLayoutProps {
  value: DisplayValue;
  size: StatSize;
  format: StatLayoutFormat;
  width: number;
  height: number;
  className?: string;
  divider?: { left?: boolean; top?: boolean };
  chartPlacement?: ChartPlacement;
  /** Background, stat and label colors. Without it the panel keeps the theme's colors. */
  colors?: Pick<StatColors, 'background' | 'text' | 'label'>;
  /** Makes the panel a button, used as the data links menu target. */
  onClick?: MouseEventHandler<HTMLElement>;
  /** Comparison badge: top right on small, below the stat on medium and large. */
  comparison?: ReactNode;
  /**
   * Renders the chart in the space the layout gives it. It is not called when that space is too small for
   * a chart.
   */
  renderChart?: (size: ChartBox) => ReactNode;
}

export interface ChartBox {
  width: number;
  height: number;
  placement: ChartPlacement;
}

/**
 * - backdrop: small and medium wide. The chart runs along the bottom, behind the stat, inset by the text padding.
 * - beside: large wide. A separate chart to the right of the text.
 * - below: large tall. A separate chart below the text.
 * - below-bleed: medium tall. The chart runs along the bottom, below the stat, inset by the text padding.
 */
export type ChartPlacement = 'backdrop' | 'beside' | 'below' | 'below-bleed';

export function getChartPlacement(size: StatSize, format: StatLayoutFormat): ChartPlacement {
  if (format === 'tall') {
    return size === 'large' ? 'below' : 'below-bleed';
  }
  return size === 'large' ? 'beside' : 'backdrop';
}

// Share of the panel height the backdrop chart covers.
const BACKDROP_HEIGHT: Record<StatSize, number> = { small: 0.55, medium: 0.5, large: 0.5 };

const SMALL_BACKDROP_GAP = 4;
const MIN_CHART_WIDTH = 48;
const MIN_CHART_HEIGHT = 24;

function getChartBox(
  placement: ChartPlacement,
  size: StatSize,
  panel: { width: number; height: number },
  textLength: number,
  padding: number,
  gap: number
): ChartBox {
  switch (placement) {
    case 'backdrop':
      return {
        placement,
        width: panel.width - 2 * padding,
        height: Math.min(
          panel.height * BACKDROP_HEIGHT[size],
          panel.height - padding - textLength - (size === 'small' ? SMALL_BACKDROP_GAP : gap)
        ),
      };
    case 'beside':
      return {
        placement,
        width: panel.width - 2 * padding - textLength - gap,
        height: panel.height - 2 * padding,
      };
    case 'below':
      return {
        placement,
        width: panel.width - 2 * padding,
        height: panel.height - 2 * padding - textLength - gap,
      };
    case 'below-bleed':
      return { placement, width: panel.width - 2 * padding, height: panel.height - padding - textLength - gap };
  }
}

export const StatLayout = memo(
  ({
    value,
    size,
    format,
    width,
    height,
    className,
    divider,
    chartPlacement,
    colors,
    onClick,
    comparison,
    renderChart,
  }: StatLayoutProps) => {
    const theme = useTheme2();
    const spec = getTypeSpec(size);
    const badgeInHeader = size !== 'large';
    const placement = chartPlacement ?? getChartPlacement(size, format);
    const padding = theme.spacing.gridSize * (size === 'small' ? 1.5 : 2);
    const gap = theme.spacing.gridSize;
    const styles = useStyles2(
      getStyles,
      spec,
      format,
      placement,
      padding,
      Boolean(divider?.left),
      Boolean(divider?.top)
    );

    const [textLength, setTextLength] = useState<number>();
    const dimension = placement === 'beside' ? 'width' : 'height';
    const measureText = useCallback(
      (element: HTMLElement | null) => {
        if (!element) {
          return;
        }
        let current: number | undefined;
        const measure = () => {
          const next = parseFloat(getComputedStyle(element)[dimension]) || 0;
          if (next !== current) {
            current = next;
            setTextLength(next);
          }
        };
        measure();
        const observer = new ResizeObserver(measure);
        observer.observe(element);
        return () => observer.disconnect();
      },
      [dimension]
    );
    const measureRef = renderChart && measureText;

    const box =
      textLength === undefined ? undefined : getChartBox(placement, size, { width, height }, textLength, padding, gap);
    const chart =
      renderChart && box && box.width >= MIN_CHART_WIDTH && box.height >= MIN_CHART_HEIGHT
        ? renderChart({ ...box, width: Math.floor(box.width), height: Math.floor(box.height) })
        : null;

    const label = value.title && (
      <div className={styles.label} style={{ color: colors?.label }}>
        {value.title}
      </div>
    );
    const panelStyle = { width, height, color: colors?.text, background: colors?.background };

    const content = (
      <>
        <Stack
          ref={placement === 'backdrop' ? undefined : measureRef}
          direction="column"
          alignItems="flex-start"
          justifyContent={placement === 'backdrop' || format === 'tall' ? 'flex-start' : 'center'}
          gap={0}
          minWidth={0}
          flex={placement === 'backdrop' ? '1 1 auto' : undefined}
          maxWidth={placement === 'backdrop' ? '100%' : undefined}
        >
          <div className={styles.head} ref={placement === 'backdrop' ? measureRef : undefined}>
            {badgeInHeader
              ? (value.title || comparison) && (
                  <div className={styles.header}>
                    {label}
                    {comparison}
                  </div>
                )
              : label}
            <div className={cx(styles.stat, !value.title && !(badgeInHeader && comparison) && styles.statWithoutLabel)}>
              <span>
                {value.prefix}
                {value.text}
              </span>
              {value.suffix && <span className={styles.unit}>{value.suffix}</span>}
            </div>
          </div>
          {!badgeInHeader && comparison}
        </Stack>
        {chart && <div className={styles.chart}>{chart}</div>}
      </>
    );

    if (onClick) {
      return (
        <button
          type="button"
          className={cx(clearButtonStyles(theme), styles.panel, className)}
          style={panelStyle}
          data-layout={format}
          data-divider={getDividerAttribute(divider)}
          onClick={onClick}
        >
          {content}
        </button>
      );
    }

    return (
      <div
        className={cx(styles.panel, className)}
        style={panelStyle}
        data-layout={format}
        data-divider={getDividerAttribute(divider)}
      >
        {content}
      </div>
    );
  }
);
StatLayout.displayName = 'StatLayout';

function getDividerAttribute(divider?: { left?: boolean; top?: boolean }) {
  const sides = [divider?.left && 'left', divider?.top && 'top'].filter(Boolean);
  return sides.length ? sides.join(' ') : undefined;
}

function getDividerStyles(theme: GrafanaTheme2) {
  return {
    content: '""',
    position: 'absolute' as const,
    zIndex: 2,
    pointerEvents: 'none' as const,
    background: colorManipulator.alpha(theme.colors.text.primary, 0.16),
  };
}

const getStyles = (
  theme: GrafanaTheme2,
  spec: StatTypeSpec,
  format: StatLayoutFormat,
  placement: ChartPlacement,
  padding: number,
  dividerLeft: boolean,
  dividerTop: boolean
) => ({
  panel: css({
    position: 'relative',
    isolation: 'isolate',
    display: 'flex',
    flexDirection: format === 'tall' ? 'column' : 'row',
    gap: theme.spacing(1),
    padding,
    boxSizing: 'border-box',
    overflow: 'hidden',
    textAlign: 'left',
    color: theme.colors.text.primary,
    ...(dividerLeft && { '&::before': { ...getDividerStyles(theme), left: 0, top: 0, bottom: 0, width: 1 } }),
    ...(dividerTop && { '&::after': { ...getDividerStyles(theme), left: 0, right: 0, top: 0, height: 1 } }),
  }),
  head: css({
    display: 'flex',
    flexDirection: 'column',
    alignItems: 'flex-start',
    alignSelf: 'stretch',
    minWidth: 0,
  }),
  header: css({
    display: 'flex',
    alignItems: 'center',
    justifyContent: 'flex-end',
    gap: theme.spacing(1),
    alignSelf: 'stretch',
    minWidth: 0,
  }),
  label: css({
    fontFamily: theme.typography.fontFamily,
    fontSize: spec.labelFontSize,
    lineHeight: `${spec.labelLineHeight}px`,
    color: theme.colors.text.secondary,
    marginRight: 'auto',
    minWidth: 0,
    overflow: 'hidden',
    textOverflow: 'ellipsis',
    whiteSpace: 'nowrap',
  }),
  stat: css({
    display: 'flex',
    alignItems: 'baseline',
    gap: theme.spacing(0.5),
    fontFamily: spec.statFontFamily,
    fontSize: spec.statFontSize,
    fontWeight: spec.statFontWeight,
    fontVariantNumeric: 'tabular-nums',
    lineHeight: 1.1,
    whiteSpace: 'nowrap',
  }),
  statWithoutLabel: css({
    marginTop: placement === 'backdrop' || format === 'tall' ? -Math.round(spec.statFontSize * 0.27) : 0,
  }),
  unit: css({
    fontSize: spec.unitFontSize,
  }),
  chart: css(
    placement === 'backdrop' || placement === 'below-bleed'
      ? {
          position: 'absolute',
          // Lines up with the text, and sits on the bottom edge of the panel.
          left: padding,
          bottom: 0,
          // Below the text. The panel isolates its stacking context, so this stays above the panel background.
          zIndex: -1,
        }
      : {
          flex: 1,
          display: 'flex',
          alignItems: format === 'tall' ? 'flex-start' : 'center',
          justifyContent: 'flex-end',
          minWidth: 0,
          minHeight: 0,
        }
  ),
});
