import { css } from '@emotion/css';

import { type GrafanaTheme2 } from '@grafana/data';

import { getButtonFocusStyles, getMouseFocusStyles } from '../../themes/mixins';
import { contrastingOverlay, darkenColor, lightenColor } from '../../utils/cssColor';
import { getPropertiesForButtonSize } from '../Forms/commonStyles';

// On hover the background takes a 15% tint of the color, and the border and text move 25% away from the banner's
// background, the step Button takes for its outline border on hover: lighter in dark themes and darker in light ones.
// The direction follows the theme mode, not the color, because a mid-tone label on a dark banner counts as dark and
// would otherwise darken towards the background. On a saturated background the tint would move the background
// towards a label that can't get any lighter or darker, so it takes 15% black behind a light label and 15% white
// behind a dark one instead, and the label stays as it is.
const getHoverBackgroundColor = (color: string, saturated?: boolean) =>
  saturated ? contrastingOverlay(color, 0.15) : `color-mix(in srgb, ${color} 15%, transparent)`;

const getHoverColor = (theme: GrafanaTheme2, color: string, saturated?: boolean) => {
  if (saturated) {
    return color;
  }

  return theme.isDark ? lightenColor(color, 0.25) : darkenColor(color, 0.25);
};

export const getStyles = (theme: GrafanaTheme2, color: string, saturated: boolean | undefined, iconOnly: boolean) => {
  const hoverColor = getHoverColor(theme, color, saturated);
  const { height, padding, fontSize } = getPropertiesForButtonSize('md', theme);
  const focusStyle = getButtonFocusStyles(theme);
  const paddingMinusBorder = theme.spacing.gridSize * padding - 1;

  return {
    button: css({
      label: 'button',
      display: 'inline-flex',
      alignItems: 'center',
      gap: theme.spacing(1),
      fontSize,
      fontWeight: theme.typography.fontWeightMedium,
      fontFamily: theme.typography.fontFamily,
      padding: `0 ${paddingMinusBorder}px`,
      height: theme.spacing(height),
      // Deduct border from line-height for perfect vertical centering on windows and linux
      lineHeight: `${theme.spacing.gridSize * height - 2}px`,
      verticalAlign: 'middle',
      cursor: 'pointer',
      borderRadius: theme.shape.radius.default,
      '&:focus': focusStyle,
      '&:focus-visible': focusStyle,
      '&:focus:not(:focus-visible)': getMouseFocusStyles(theme),
      background: 'transparent',
      color,
      border: `1px solid ${color}`,
      '&:hover': {
        background: getHoverBackgroundColor(color, saturated),
        borderColor: hoverColor,
        color: hoverColor,
      },
      '&:active': {
        background: 'transparent',
      },

      [theme.transitions.handleMotion('no-preference', 'reduce')]: {
        transition: theme.transitions.create(['background-color', 'border-color', 'color'], {
          duration: theme.transitions.duration.short,
        }),
      },
    }),
    icon: iconOnly
      ? css({
          // Important not to set margin bottom here as it would override internal icon bottom margin
          marginRight: theme.spacing(-padding / 2),
          marginLeft: theme.spacing(-padding / 2),
        })
      : undefined,
    content: css({
      display: 'flex',
      flexDirection: 'row',
      alignItems: 'center',
      whiteSpace: 'nowrap',
      overflow: 'hidden',
      height: '100%',
    }),
  };
};
