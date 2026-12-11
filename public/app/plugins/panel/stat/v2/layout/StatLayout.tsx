import { css, cx } from '@emotion/css';
import { memo, type MouseEventHandler, type ReactNode } from 'react';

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
  /** Chart, rendered to the right (wide) or below (tall). */
  chart?: ReactNode;
}

export const StatLayout = memo(
  ({ value, size, format, width, height, className, onClick, comparison, chart }: StatLayoutProps) => {
    const theme = useTheme2();
    const spec = getTypeSpec(size);
    const styles = useStyles2(getStyles, spec, format);

    const content = (
      <>
        <Stack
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
    minWidth: 0,
    minHeight: 0,
  }),
});
