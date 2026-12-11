import { css } from '@emotion/css';

import { type GrafanaTheme2 } from '@grafana/data';
import { useStyles2 } from '@grafana/ui';
import pagesSvg from 'img/icons/unicons/pages.svg';

/** The `pages` icon painted with the theme's AI gradient, so it reads as a page the Assistant makes. */
export function PagesIcon() {
  const styles = useStyles2(getStyles);
  // The test id Grafana's Icon gives `pages`. 
  return <span className={styles.icon} aria-hidden data-testid="icon-pages" />;
}

function getStyles(theme: GrafanaTheme2) {
  // The icon's shape masks the gradient, so the token paints it as it is.
  const mask = `url(${pagesSvg}) center / contain no-repeat`;
  return {
    icon: css({
      display: 'inline-block',
      flexShrink: 0,
      // What Icon's `lg` draws at, which is the size Sidebar.Button gives its icons.
      width: 18,
      height: 18,
      background: theme.colors.gradients.ai,
      mask,
      WebkitMask: mask,
    }),
  };
}
