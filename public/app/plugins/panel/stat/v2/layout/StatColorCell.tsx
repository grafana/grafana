import { css, cx } from '@emotion/css';
import { memo, type MouseEventHandler, type ReactNode } from 'react';

import { type GrafanaTheme2 } from '@grafana/data';
import { clearButtonStyles, measureText, useStyles2, useTheme2 } from '@grafana/ui';

import { BACKDROP_HEIGHT, type ChartBox, MIN_CHART_HEIGHT, MIN_CHART_WIDTH } from './StatLayout';
import { getTypeSpec } from './typeSpec';

const PADDING = 1.5;
const MIN_BADGE_SCALE = 0.65;
const MAX_BADGE_SCALE = 4;

export interface StatColorCellProps {
  title: string;
  background?: string;
  width: number;
  height: number;
  className?: string;
  onClick?: MouseEventHandler<HTMLElement>;
  badge?: ReactNode;
  badgeText?: string;
  renderChart?: (box: ChartBox) => ReactNode;
}

function getBadgeScale(text: string, width: number, height: number): number {
  const { badgeHeight } = getTypeSpec('small');
  const badgeWidth = measureText(text, badgeHeight * 0.7).width + badgeHeight * 1.5;
  return Math.min((width * 0.9) / badgeWidth, (height * 0.8) / badgeHeight, MAX_BADGE_SCALE);
}

export const StatColorCell = memo(
  ({ title, background, width, height, className, onClick, badge, badgeText, renderChart }: StatColorCellProps) => {
    const theme = useTheme2();
    const styles = useStyles2(getStyles);

    const chartWidth = Math.floor(width - 2 * PADDING * theme.spacing.gridSize);
    const chartHeight = Math.floor(height * BACKDROP_HEIGHT.small);
    const hasChart = Boolean(renderChart) && chartWidth >= MIN_CHART_WIDTH && chartHeight >= MIN_CHART_HEIGHT;
    const badgeSpace = hasChart ? height - chartHeight : height;
    const badgeScale = badgeText ? getBadgeScale(badgeText, width, badgeSpace) : 0;

    const content = (
      <>
        {badgeScale >= MIN_BADGE_SCALE && (
          <div inert className={styles.badge} style={{ height: badgeSpace }}>
            <div style={{ transform: `scale(${badgeScale})` }}>{badge}</div>
          </div>
        )}
        {hasChart && (
          <div inert className={styles.chart}>
            {renderChart?.({ placement: 'backdrop', width: chartWidth, height: chartHeight })}
          </div>
        )}
      </>
    );

    if (onClick) {
      return (
        <button
          type="button"
          className={cx(clearButtonStyles(theme), styles.cell, className)}
          style={{ width, height, background }}
          title={title}
          onClick={onClick}
        >
          {content}
        </button>
      );
    }

    return (
      <div role="img" className={cx(styles.cell, className)} style={{ width, height, background }} title={title}>
        {content}
      </div>
    );
  }
);
StatColorCell.displayName = 'StatColorCell';

const getStyles = (theme: GrafanaTheme2) => ({
  cell: css({
    position: 'relative',
    overflow: 'hidden',
  }),
  badge: css({
    position: 'absolute',
    top: 0,
    width: '100%',
    display: 'flex',
    alignItems: 'center',
    justifyContent: 'center',
  }),
  chart: css({
    position: 'absolute',
    left: theme.spacing(PADDING),
    bottom: 0,
  }),
});
