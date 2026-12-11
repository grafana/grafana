import { css } from '@emotion/css';
import { useId } from 'react';

import { Icon, type IconSize, useStyles2, useTheme2 } from '@grafana/ui';

interface AssistantIconProps {
  size?: IconSize;
}

/**
 * The Grafana Assistant sparkle with the orange to purple gradient of the top bar's Assistant button, so the
 * Assistant looks the same wherever the page offers it.
 */
export function AssistantIcon({ size = 'md' }: AssistantIconProps) {
  const theme = useTheme2();
  // The id is unique per icon, because the page shows one icon in every recommendation row.
  const gradientId = `drilldown-assistant-gradient-${useId().replace(/:/g, '')}`;
  const styles = useStyles2(getStyles, gradientId);

  return (
    <span className={styles.icon} data-testid="assistant-icon">
      <svg width="0" height="0" className={styles.defs} aria-hidden focusable="false">
        <defs>
          <linearGradient id={gradientId} gradientUnits="userSpaceOnUse" x1="0" y1="0" x2="32" y2="32">
            <stop offset="0%" stopColor={theme.visualization.getColorByName('orange')} />
            <stop offset="80%" stopColor={theme.visualization.getColorByName('dark-purple')} />
          </linearGradient>
        </defs>
      </svg>
      <Icon name="ai-sparkle" size={size} />
    </span>
  );
}

const getStyles = (_theme: unknown, gradientId: string) => ({
  icon: css({
    display: 'inline-flex',
    '& svg path': {
      fill: `url(#${gradientId})`,
      stroke: `url(#${gradientId})`,
    },
  }),
  defs: css({
    position: 'absolute',
  }),
});
