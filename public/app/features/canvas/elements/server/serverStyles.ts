import { css } from '@emotion/css';

import { type GrafanaTheme2 } from '@grafana/data';

import { type ServerData } from './server';

export const getServerStyles = (data: ServerData | undefined) => (theme: GrafanaTheme2) => {
  const outlineColor = theme.colors.text.primary;
  return {
    bulb: css({
      '@keyframes blink': {
        '0%': {
          fillOpacity: 0,
        },
        '50%': {
          fillOpacity: 1,
        },
        '100%': {
          fillOpacity: 0,
        },
      },
    }),
    server: css({
      fill: data?.statusColor ?? 'transparent',
    }),
    circle: css({
      [theme.transitions.handleMotion('no-preference', 'reduce')]: {
        animation: `blink ${data?.blinkRate ? 1 / data.blinkRate : 0}s infinite step-end`,
      },
      fill: data?.bulbColor,
      stroke: 'none',
    }),
    circleBack: css({
      fill: outlineColor,
      stroke: 'none',
      opacity: 1,
    }),
    outline: css({
      stroke: outlineColor,
      strokeLinecap: 'round',
      strokeLinejoin: 'round',
      strokeWidth: '4px',
    }),
  };
};
