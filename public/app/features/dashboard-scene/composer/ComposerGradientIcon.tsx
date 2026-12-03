import { css } from '@emotion/css';

import { type GrafanaTheme2 } from '@grafana/data';
import { useStyles2 } from '@grafana/ui';
import aiSelectSvg from 'img/icons/unicons/ai-select.svg';

/**
 * Composer's `ai-select` icon painted with the theme's AI gradient (`theme.colors.gradients.ai`), as the Assistant
 * paints Composer's icon on pages, so the two look the same.
 */
export function ComposerGradientIcon() {
  const styles = useStyles2(getStyles);
  // The test id Grafana's Icon gives `ai-select`.
  return <span className={styles.icon} aria-hidden data-testid="icon-ai-select" />;
}

function getStyles(theme: GrafanaTheme2) {
  // The icon's shape masks the gradient, so the token paints it as it is.
  const mask = `url(${aiSelectSvg}) center / contain no-repeat`;
  return {
    icon: css({
      display: 'inline-block',
      flexShrink: 0,
      width: theme.spacing(2),
      height: theme.spacing(2),
      background: theme.colors.gradients.ai,
      mask,
      WebkitMask: mask,
    }),
  };
}
