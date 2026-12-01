import { css, cx } from '@emotion/css';
import { memo, type MouseEventHandler, type ReactNode } from 'react';
import useMeasure from 'react-use/lib/useMeasure';

import { type DisplayValue, type GrafanaTheme2 } from '@grafana/data';
import { clearButtonStyles, Stack, useStyles2, useTheme2 } from '@grafana/ui';

import { type StatLayoutFormat, type StatSize } from '../types';

import { getTypeSpec, type StatTypeSpec } from './typeSpec';

export interface StatLayoutProps {
  value: DisplayValue;
  size: StatSize;
  format: StatLayoutFormat;
  width: number;
  height: number;
  className?: string;
  /** Makes the panel a button, used as the data links menu target. */
  onClick?: MouseEventHandler<HTMLElement>;
  /** Comparison badge, rendered below the stat. */
  comparison?: ReactNode;
  /**
   * Renders the chart in the space left next to (wide) or below (tall) the text, so it never overlaps the
   * label, stat or comparison. It is not called when that space is too small for a chart.
   */
  renderChart?: (size: { width: number; height: number }) => ReactNode;
}

const MIN_CHART_WIDTH = 48;
const MIN_CHART_HEIGHT = 32;

export const StatLayout = memo(
  ({ value, size, format, width, height, className, onClick, comparison, renderChart }: StatLayoutProps) => {
    const theme = useTheme2();
    const spec = getTypeSpec(size);
    const styles = useStyles2(getStyles, spec, format);
    const [textRef, textSize] = useMeasure<HTMLDivElement>();

    const padding = theme.spacing.gridSize * 2;
    const gap = theme.spacing.gridSize;
    const chartSize =
      format === 'tall'
        ? { width: width - 2 * padding, height: height - 2 * padding - textSize.height - gap }
        : { width: width - 2 * padding - textSize.width - gap, height: height - 2 * padding };
    const chart =
      renderChart && chartSize.width >= MIN_CHART_WIDTH && chartSize.height >= MIN_CHART_HEIGHT
        ? renderChart({ width: Math.floor(chartSize.width), height: Math.floor(chartSize.height) })
        : null;

    const content = (
      <>
        <Stack
          ref={textRef}
          direction="column"
          alignItems="flex-start"
          justifyContent={format === 'tall' ? 'flex-start' : 'center'}
          gap={0}
          minWidth={0}
        >
          {value.title && <div className={styles.label}>{value.title}</div>}
          <div className={styles.stat}>
            <span>
              {value.prefix}
              {value.text}
            </span>
            {value.suffix && <span className={styles.unit}>{value.suffix}</span>}
          </div>
          {comparison}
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
          onClick={onClick}
        >
          {content}
        </button>
      );
    }

    return (
      <div className={cx(styles.panel, className)} style={{ width, height }} data-layout={format}>
        {content}
      </div>
    );
  }
);
StatLayout.displayName = 'StatLayout';

const getStyles = (theme: GrafanaTheme2, spec: StatTypeSpec, format: StatLayoutFormat) => ({
  panel: css({
    display: 'flex',
    flexDirection: format === 'tall' ? 'column' : 'row',
    gap: theme.spacing(1),
    padding: theme.spacing(2),
    boxSizing: 'border-box',
    overflow: 'hidden',
    textAlign: 'left',
    color: theme.colors.text.primary,
  }),
  label: css({
    fontFamily: theme.typography.fontFamily,
    fontSize: spec.labelFontSize,
    lineHeight: `${spec.labelLineHeight}px`,
    color: theme.colors.text.secondary,
    maxWidth: '100%',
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
  unit: css({
    fontSize: spec.unitFontSize,
  }),
  chart: css({
    flex: 1,
    display: 'flex',
    alignItems: format === 'tall' ? 'flex-start' : 'center',
    justifyContent: 'flex-end',
    minWidth: 0,
    minHeight: 0,
  }),
});
