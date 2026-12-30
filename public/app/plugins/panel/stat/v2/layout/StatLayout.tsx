import { css, cx } from '@emotion/css';
import { memo, type MouseEventHandler, type ReactNode } from 'react';
import useMeasure from 'react-use/lib/useMeasure';

import { colorManipulator, type DisplayValue, formattedValueToString, type GrafanaTheme2 } from '@grafana/data';
import { clearButtonStyles, Stack, useStyles2, useTheme2 } from '@grafana/ui';

import { type StatColors } from '../color/statColors';
import { type StatLayoutFormat, type StatSize } from '../types';

import { getNameBox, getNameFontSize, isBadgeInHeader, NAME_LINE_HEIGHT } from './nameLayout';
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
  widestName?: string;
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
export const BACKDROP_HEIGHT: Record<StatSize, number> = { small: 0.55, medium: 0.5, large: 0.5 };

const SMALL_BACKDROP_GAP = 4;
export const MIN_CHART_WIDTH = 48;
export const MIN_CHART_HEIGHT = 24;

function getChartBox(
  placement: ChartPlacement,
  size: StatSize,
  panel: { width: number; height: number },
  text: { width: number },
  head: { height: number },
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
          panel.height - padding - head.height - (size === 'small' ? SMALL_BACKDROP_GAP : gap)
        ),
      };
    case 'beside':
      return {
        placement,
        width: panel.width - 2 * padding - text.width - gap,
        height: panel.height - 2 * padding,
      };
    case 'below':
      return {
        placement,
        width: panel.width - 2 * padding,
        height: panel.height - 2 * padding - head.height - gap,
      };
    case 'below-bleed':
      return { placement, width: panel.width - 2 * padding, height: panel.height - padding - head.height - gap };
  }
}

function canHoldChart({ width, height }: ChartBox): boolean {
  return width >= MIN_CHART_WIDTH && height >= MIN_CHART_HEIGHT;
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
    widestName,
    colors,
    onClick,
    comparison,
    renderChart,
  }: StatLayoutProps) => {
    const theme = useTheme2();
    const spec = getTypeSpec(size);
    const nameOnly = Boolean(widestName);
    const badgeInHeader = isBadgeInHeader(size, nameOnly);
    const placement = chartPlacement ?? getChartPlacement(size, format);
    const padding = theme.spacing.gridSize * (size === 'small' ? 1.5 : 2);
    const gap = theme.spacing.gridSize;
    const styles = useStyles2(getStyles, spec, format, placement, padding, divider, colors);
    const [textRef, textSize] = useMeasure<HTMLDivElement>();
    const [headRef, headSize] = useMeasure<HTMLDivElement>();

    const box = getChartBox(placement, size, { width, height }, textSize, headSize, padding, gap);
    const chart =
      renderChart && canHoldChart(box)
        ? renderChart({ ...box, width: Math.floor(box.width), height: Math.floor(box.height) })
        : null;

    const hasComparison = Boolean(comparison);
    const nameBox =
      widestName && size !== 'small' ? getNameBox(widestName, size, width - 2 * padding, hasComparison) : undefined;
    const leavesRoom =
      Boolean(renderChart) &&
      (!nameBox || canHoldChart(getChartBox(placement, size, { width, height }, nameBox, nameBox, padding, gap)));
    const nameFontSize = widestName
      ? getNameFontSize(widestName, { size, height, hasChart: leavesRoom, hasComparison })
      : undefined;

    const fillsPanel = placement === 'backdrop' || (nameOnly && !leavesRoom && !chart);
    const centered = placement === 'beside' || (nameOnly && !chart);
    const label = nameOnly ? (
      <div className={cx(styles.label, styles.name)} title={[value.title, formattedValueToString(value)].join('\n')}>
        <span style={{ fontSize: nameFontSize }}>{value.title}</span>
      </div>
    ) : (
      value.title && <div className={styles.label}>{value.title}</div>
    );

    const content = (
      <>
        <Stack
          ref={textRef}
          direction="column"
          alignItems="flex-start"
          justifyContent={centered ? 'center' : 'flex-start'}
          gap={0}
          minWidth={nameBox ? `${nameBox.width}px` : 0}
          minHeight={nameOnly ? 0 : undefined}
          flex={fillsPanel ? '1 1 auto' : undefined}
          maxWidth={placement === 'backdrop' ? '100%' : undefined}
        >
          <div className={cx(styles.head, nameOnly && styles.nameHead)} ref={headRef}>
            {badgeInHeader
              ? (value.title || comparison) && (
                  <div className={styles.header}>
                    {label}
                    {comparison}
                  </div>
                )
              : label}
            {!nameOnly && (
              <div
                className={cx(styles.stat, !value.title && !(badgeInHeader && comparison) && styles.statWithoutLabel)}
              >
                <span>
                  {value.prefix}
                  {value.text}
                </span>
                {value.suffix && <span className={styles.unit}>{value.suffix}</span>}
              </div>
            )}
            {!badgeInHeader && comparison}
          </div>
        </Stack>
        {chart && <div className={styles.chart}>{chart}</div>}
      </>
    );

    if (onClick) {
      return (
        <button
          type="button"
          className={cx(clearButtonStyles(theme), styles.panel, className)}
          style={{ width, height }}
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
        style={{ width, height }}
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
  divider?: { left?: boolean; top?: boolean },
  colors?: Pick<StatColors, 'background' | 'text' | 'label'>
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
    color: colors?.text ?? theme.colors.text.primary,
    background: colors?.background,
    ...(divider?.left && { '&::before': { ...getDividerStyles(theme), left: 0, top: 0, bottom: 0, width: 1 } }),
    ...(divider?.top && { '&::after': { ...getDividerStyles(theme), left: 0, right: 0, top: 0, height: 1 } }),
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
    color: colors?.label ?? theme.colors.text.secondary,
    marginRight: 'auto',
    minWidth: 0,
    overflow: 'hidden',
    textOverflow: 'ellipsis',
    whiteSpace: 'nowrap',
  }),
  nameHead: css({
    lineHeight: 1.3,
  }),
  name: css({
    containerType: 'inline-size',
    flex: 1,
    width: '100%',
    lineHeight: NAME_LINE_HEIGHT,
    color: 'inherit',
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
