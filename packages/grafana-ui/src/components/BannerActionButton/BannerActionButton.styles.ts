import { css } from '@emotion/css';

import { type GrafanaTheme2 } from '@grafana/data';

import { getButtonFocusStyles, getMouseFocusStyles } from '../../themes/mixins';
import { contrastingOverlay, readableTextColor } from '../../utils/cssColor';
import { type BannerSeverity } from '../Banner/types';

// The medium button size, in theme spacing units.
const PADDING = 1.5;

type HoverColors = { background: string; text: string };

/**
 * The fill for a saturated banner background: black in light themes and white in dark ones. Hardcoded because the
 * theme has no token that is pure black or pure white in every theme.
 */
const getSaturatedForeground = (theme: GrafanaTheme2) => (theme.isLight ? '#000000' : '#ffffff');

// The hover fill moves 15% away from the label, towards black behind a light label and towards white behind a dark
// one, so that their contrast rises on hover. The theme's own solid-button shade follows the theme mode instead, and
// on a light banner it lightens a dark fill towards the banner-colored label.
const getHoverFill = (fill: string, label: string) =>
  `color-mix(in oklab, ${fill}, ${contrastingOverlay(label, 1)} 15%)`;

// The saturated foreground is already black or white, as far from its label as it can be, so moving it away from the
// label would not change it. Its hover moves it 15% towards the label instead, which keeps a contrast of about 15:1.
const getSaturatedForegroundHoverFill = (fill: string, label: string) => `color-mix(in srgb, ${fill}, ${label} 15%)`;

// The fill: a severity's text color, which is the icon color of a banner of that severity, the custom color, or the
// saturated foreground.
const getFillColor = (theme: GrafanaTheme2, severity?: BannerSeverity, customColor?: string) => {
  if (severity) {
    return theme.colors[severity].text;
  }

  return customColor ?? getSaturatedForeground(theme);
};

// A solid fill, like a primary Button. The text is the color passed, which Banner sets to its own background, or
// otherwise black or white, whichever contrasts more with the fill, as the button can't know what it sits on. The
// hover moves the fill away from the label, or towards it for the saturated foreground, unless Banner passes its own
// hover colors.
const getAppearanceStyles = (
  theme: GrafanaTheme2,
  severity?: BannerSeverity,
  customColor?: string,
  textColor?: string,
  hoverColors?: HoverColors
) => {
  const fill = getFillColor(theme, severity, customColor);
  const text = textColor ?? readableTextColor(fill);
  const hoverFill = severity || customColor ? getHoverFill(fill, text) : getSaturatedForegroundHoverFill(fill, text);

  return {
    background: fill,
    color: text,
    border: '1px solid transparent',
    '&:hover': {
      background: hoverColors?.background ?? hoverFill,
      borderColor: 'transparent',
      color: hoverColors?.text ?? text,
    },
    '&:active': {
      background: fill,
    },
  };
};

export const getStyles = (
  theme: GrafanaTheme2,
  iconOnly: boolean,
  severity?: BannerSeverity,
  customColor?: string,
  textColor?: string,
  hoverColors?: HoverColors
) => {
  const height = theme.components.height.md;
  const disabledStyles = {
    cursor: 'not-allowed',
    boxShadow: 'none',
    color: theme.colors.text.disabled,
    transition: 'none',
    background: 'transparent',
    border: `1px solid ${theme.colors.border.weak}`,
  };
  const focusStyle = getButtonFocusStyles(theme);
  const paddingMinusBorder = theme.spacing.gridSize * PADDING - 1;

  return {
    button: css({
      label: 'button',
      display: 'inline-flex',
      alignItems: 'center',
      gap: theme.spacing(1),
      fontSize: theme.typography.size.md,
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
      ...getAppearanceStyles(theme, severity, customColor, textColor, hoverColors),
      ':disabled': disabledStyles,
      '&[disabled]': disabledStyles,

      [theme.transitions.handleMotion('no-preference', 'reduce')]: {
        transition: theme.transitions.create(['background-color', 'border-color', 'color'], {
          duration: theme.transitions.duration.short,
        }),
      },
    }),
    disabled: css(disabledStyles, {
      '&:hover': css(disabledStyles),
      '&:focus': css(disabledStyles),
      '&:focus-visible': css(disabledStyles),
    }),
    icon: iconOnly
      ? css({
          // Important not to set margin bottom here as it would override internal icon bottom margin
          marginRight: theme.spacing(-PADDING / 2),
          marginLeft: theme.spacing(-PADDING / 2),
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
