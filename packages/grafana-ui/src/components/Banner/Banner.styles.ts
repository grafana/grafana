import { type GrafanaTheme2 } from '@grafana/data';

import { contrastingOverlay } from '../../utils/cssColor';

import { getOpaqueBackgroundColor } from './AbstractBanner.styles';
import { type BannerSeverity } from './types';
import { type BannerActionColor } from './utils';

export type BannerThemeColor = 'primary' | 'secondary' | 'tertiary' | 'accent';

export interface BannerCustomColors {
  backgroundColor: string;
  borderColor: string;
  iconColor: string;
  textColor: string;
}

interface BannerColors extends BannerCustomColors {
  emphasisColor?: string;
  dismissIconColor?: string;
  saturated?: boolean;
  actionColor: BannerActionColor;
}

type BannerColorOptions =
  | { severity: BannerSeverity; prominent?: boolean }
  | { severity?: undefined; themeColor?: BannerThemeColor; customColors?: BannerCustomColors };

/**
 * The colors of a Banner, which it passes to AbstractBanner.
 *
 * - A severity uses its subtle colors from the theme, or the banner.prominent tokens when the banner is prominent.
 * - A neutral banner uses custom colors when they are passed. Otherwise it uses the banner.neutral tokens of its theme
 *   color with the visual refresh, and the theme color's transparent colors without it, as the other themes style
 *   banners. The tokens don't depend on the flag, which Grafana sets at runtime on every theme.
 */
export const getBannerColors = (theme: GrafanaTheme2, options: BannerColorOptions): BannerColors => {
  const visualRefreshEnabled = theme.flags.visualDesignRefresh;

  if (options.severity) {
    const { severity } = options;
    const color = theme.colors[severity];

    if (options.prominent) {
      const { background, iconBoxBackground, text, border } = theme.components.banner.prominent[severity];

      return {
        backgroundColor: background,
        borderColor: visualRefreshEnabled ? border : color.borderTransparent,
        iconColor: text,
        textColor: text,
        emphasisColor: iconBoxBackground,
        dismissIconColor: text,
        saturated: true,
        // In light themes with the visual refresh, a prominent banner's text is black, and an action filled with it
        // would be a black button. It takes the severity's own colors instead: a fill halfway between the text color,
        // which hardly stands out from the saturated background, and the emphasized text color, which looks too dark,
        // and the pale subtle background as the label.
        actionColor:
          visualRefreshEnabled && theme.isLight
            ? {
                severity: undefined,
                customColor: `color-mix(in oklab, ${color.text}, ${color.textEmphasis})`,
                textColor: getOpaqueBackgroundColor(theme, color.subtleBackground),
              }
            : { severity: undefined, customColor: text },
      };
    }

    return {
      backgroundColor: visualRefreshEnabled ? color.subtleBackground : color.transparent,
      borderColor: visualRefreshEnabled ? color.subtleBorder : color.borderTransparent,
      iconColor: color.text,
      textColor: visualRefreshEnabled ? color.textEmphasis : theme.colors.text.primary,
      actionColor: { severity, customColor: undefined },
    };
  }

  if (options.customColors) {
    return {
      ...options.customColors,
      actionColor: { severity: undefined, customColor: options.customColors.iconColor },
    };
  }

  const themeColor = options.themeColor ?? 'primary';

  if (visualRefreshEnabled) {
    const { background, border, icon, text } = theme.components.banner.neutral[themeColor];

    return {
      backgroundColor: background,
      borderColor: border,
      iconColor: icon,
      textColor: text,
      actionColor: { severity: undefined, customColor: icon },
    };
  }

  const color = theme.colors[themeColor];

  return {
    backgroundColor: color.transparent,
    borderColor: color.borderTransparent,
    iconColor: color.text,
    textColor: theme.colors.text.primary,
    actionColor: { severity: undefined, customColor: color.text },
  };
};

/**
 * The hover colors of a prominent banner's solid action button, in place of the button's own hover, which moves the
 * fill away from its label and would leave a white fill white. The fill takes a 15% tint of the banner's background,
 * which is also the button's label, so the label moves 25% away from the fill to keep their contrast: towards black
 * behind a light fill and towards white behind a dark one.
 */
export const getSaturatedActionHoverColors = (fill: string, label: string) => ({
  background: `color-mix(in srgb, ${fill}, ${label} 15%)`,
  text: `color-mix(in oklab, ${label}, ${contrastingOverlay(fill, 1)} 25%)`,
});
