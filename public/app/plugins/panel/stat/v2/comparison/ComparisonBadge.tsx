import { css } from '@emotion/css';
import { memo } from 'react';

import { colorManipulator, type GrafanaTheme2 } from '@grafana/data';
import { t } from '@grafana/i18n';
import { Tooltip, useStyles2 } from '@grafana/ui';

import { getTypeSpec } from '../layout/typeSpec';
import { type MeasureWidest } from '../layout/useMeasureWidest';
import { type StatSize } from '../types';

import { type ComparisonContent, type ComparisonDirection } from './comparison';

export interface ComparisonBadgeProps {
  content: ComparisonContent;
  /** The threshold or value mapping color. Only the icon and the badge background use it. */
  color: string;
  size: StatSize;
  /** Show the basis text beside the badge. */
  showBasis: boolean;
  /** Overrides the colors, for a panel with a colored fill. Without it the badge tints `color` over the panel. */
  appearance?: { background: string; icon: string; text: string };
  /** Drops the top margin, for the small size where the badge sits beside the label. */
  inline?: boolean;
}

export const ComparisonBadge = memo(({ content, color, size, showBasis, inline, appearance }: ComparisonBadgeProps) => {
  const styles = useStyles2(getStyles, color, getTypeSpec(size).badgeHeight, Boolean(inline), appearance);

  return (
    <div className={styles.container}>
      <Tooltip content={<ComparisonTooltip lines={content.tooltipLines} />} placement="bottom">
        <div className={styles.badge} data-testid="stat-comparison-badge">
          <Triangle direction={content.direction} className={styles.icon} />
          <span>{content.badgeText}</span>
        </div>
      </Tooltip>
      {showBasis && content.basisText && <span className={styles.basis}>{content.basisText}</span>}
    </div>
  );
});
ComparisonBadge.displayName = 'ComparisonBadge';

function ComparisonTooltip({ lines }: { lines: string[] }) {
  return (
    <>
      {lines.map((line) => (
        <div key={line}>{line}</div>
      ))}
    </>
  );
}

function Triangle({ direction, className }: { direction: ComparisonDirection; className: string }) {
  if (direction === 'flat') {
    return null;
  }

  const label = direction === 'up' ? t('stat.comparison.up', 'Up') : t('stat.comparison.down', 'Down');

  return (
    <svg className={className} viewBox="0 0 8 8" role="img" aria-label={label}>
      <path d={direction === 'up' ? 'M4 1.5 7.5 6.5H0.5Z' : 'M4 6.5 0.5 1.5H7.5Z'} fill="currentColor" />
    </svg>
  );
}

const BADGE_GAP = 0.5;
const BADGE_PADDING = 0.75;
const BADGE_MARGIN_TOP = 0.5;
const getFontSize = (height: number) => Math.round(height * 0.7);
const getIconSize = (height: number) => Math.round(height * 0.5);

export function getBadgeSize(
  theme: GrafanaTheme2,
  size: StatSize,
  texts: string[],
  showBasis: boolean,
  measureWidest: MeasureWidest
) {
  const { badgeHeight } = getTypeSpec(size);
  const { gridSize } = theme.spacing;
  const fontSize = getFontSize(badgeHeight);
  const textWidth = measureWidest(texts, theme.typography.fontFamily) * fontSize;
  const basisHeight = showBasis ? theme.typography.body.lineHeight * fontSize : 0;
  return {
    width: textWidth + getIconSize(badgeHeight) + gridSize * (BADGE_GAP + 2 * BADGE_PADDING),
    height: Math.max(badgeHeight, basisHeight) + (size === 'large' ? gridSize * BADGE_MARGIN_TOP : 0),
  };
}

// Charts can sit behind the badge, so its background is the color mixed into the panel background and
// never a transparent color.
export function getBadgeBackground(theme: GrafanaTheme2, color: string): string {
  const base = colorManipulator.decomposeColor(theme.colors.background.primary).values;
  const tint = colorManipulator.decomposeColor(colorManipulator.asHexString(color)).values;
  const weight = theme.isDark ? 0.24 : 0.16;
  const mixed = [0, 1, 2].map((i) => Math.round(tint[i] * weight + base[i] * (1 - weight)));
  return `rgb(${mixed.join(', ')})`;
}

const getStyles = (
  theme: GrafanaTheme2,
  color: string,
  height: number,
  inline: boolean,
  appearance?: { background: string; icon: string; text: string }
) => ({
  container: css({
    display: 'flex',
    alignItems: 'center',
    gap: theme.spacing(1),
    marginTop: inline ? 0 : theme.spacing(BADGE_MARGIN_TOP),
    minWidth: 0,
    maxWidth: '100%',
  }),
  badge: css({
    display: 'inline-flex',
    alignItems: 'center',
    gap: theme.spacing(BADGE_GAP),
    height,
    padding: theme.spacing(0, BADGE_PADDING),
    borderRadius: height / 2,
    background: appearance?.background ?? getBadgeBackground(theme, color),
    // Neutral text keeps contrast on any badge color.
    color: appearance?.text ?? theme.colors.text.primary,
    fontFamily: theme.typography.fontFamily,
    fontSize: getFontSize(height),
    lineHeight: 1,
    whiteSpace: 'nowrap',
  }),
  icon: css({
    width: getIconSize(height),
    height: getIconSize(height),
    color: appearance?.icon ?? color,
    flexShrink: 0,
  }),
  basis: css({
    fontSize: getFontSize(height),
    // On a colored fill the secondary text color is not readable, so the basis uses the stat's text color.
    color: appearance?.text ?? theme.colors.text.secondary,
    whiteSpace: 'nowrap',
    overflow: 'hidden',
    textOverflow: 'ellipsis',
  }),
});
