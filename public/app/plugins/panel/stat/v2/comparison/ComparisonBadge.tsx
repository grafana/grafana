import { css } from '@emotion/css';
import { memo } from 'react';

import { colorManipulator, type GrafanaTheme2 } from '@grafana/data';
import { t } from '@grafana/i18n';
import { Tooltip, useStyles2 } from '@grafana/ui';

import { getTypeSpec } from '../layout/typeSpec';
import { type StatSize } from '../types';

import { getBadgeGeometry } from './badgeGeometry';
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
  /** Overrides the size's badge height, for a stat that grows to fit its panel. */
  height?: number;
  /** Drops the top margin, for the small size where the badge sits beside the label. */
  inline?: boolean;
}

export const ComparisonBadge = memo(
  ({ content, color, size, height, showBasis, inline, appearance }: ComparisonBadgeProps) => {
    const styles = useStyles2(getStyles, color, height ?? getTypeSpec(size).badgeHeight, Boolean(inline), appearance);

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
  }
);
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
) => {
  const geometry = getBadgeGeometry(height);

  return {
    container: css({
      display: 'flex',
      alignItems: 'center',
      gap: geometry.basisGap,
      marginTop: inline ? 0 : geometry.marginTop,
      minWidth: 0,
    }),
    badge: css({
      display: 'inline-flex',
      alignItems: 'center',
      gap: geometry.iconGap,
      height,
      padding: `0 ${geometry.paddingX}px`,
      borderRadius: height / 2,
      background: appearance?.background ?? getBadgeBackground(theme, color),
      // Neutral text keeps contrast on any badge color.
      color: appearance?.text ?? theme.colors.text.primary,
      fontFamily: theme.typography.fontFamily,
      fontSize: geometry.fontSize,
      lineHeight: 1,
      whiteSpace: 'nowrap',
    }),
    icon: css({
      width: geometry.iconSize,
      height: geometry.iconSize,
      color: appearance?.icon ?? color,
      flexShrink: 0,
    }),
    basis: css({
      fontSize: geometry.fontSize,
      // On a colored fill the secondary text color is not readable, so the basis uses the stat's text color.
      color: appearance?.text ?? theme.colors.text.secondary,
      whiteSpace: 'nowrap',
      overflow: 'hidden',
      textOverflow: 'ellipsis',
    }),
  };
};
