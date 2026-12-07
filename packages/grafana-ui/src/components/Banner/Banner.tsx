import * as React from 'react';

import { selectors } from '@grafana/e2e-selectors';

import { useTheme2 } from '../../themes/ThemeContext';
import { type IconName } from '../../types/icon';

import { AbstractBanner, type AbstractBannerProps } from './AbstractBanner';
import { getOpaqueBackgroundColor } from './AbstractBanner.styles';
import {
  type BannerCustomColors,
  type BannerThemeColor,
  getBannerColors,
  getSaturatedActionHoverColors,
} from './Banner.styles';
import { type BannerSeverity } from './types';
import { getIconFromSeverity, recolorContentButtons, restyleAction, rolesBySeverity } from './utils';

export type { BannerThemeColor } from './Banner.styles';

/** A severity, for a status message, or `neutral`, for any other message, such as a feature announcement. */
export type BannerVariant = BannerSeverity | 'neutral';

// Banner sets these from its variant, theme color or custom colors.
type DerivedProps =
  | 'backgroundColor'
  | 'borderColor'
  | 'iconColor'
  | 'textColor'
  | 'emphasisColor'
  | 'dismissIconColor'
  | 'dismissButtonColor'
  | 'saturated'
  | 'dataTestId';

type NoCustomColors = { [K in keyof BannerCustomColors]?: never };

type SeverityProps = NoCustomColors & {
  /**
   * The kind of message. A severity sets the banner's colors and icon, and makes it a live region: `alert` for `error`
   * and `warning`, which screen readers announce as soon as the banner appears, and `status` for `info` and `success`,
   * which they announce reliably only when its content changes after the banner appears. `neutral`, the default, is
   * for a message without a severity, such as a feature announcement: a section landmark named by its title or
   * `aria-label`, which isn't announced.
   */
  variant: BannerSeverity;
  /**
   * Shows the banner on a saturated background, for the single most important message on a page, such as an overdue
   * invoice. Show at most one prominent banner on a page, at the top. Only for a severity.
   */
  prominent?: boolean;
  themeColor?: never;
};

type NeutralThemeColorProps = NoCustomColors & {
  variant?: 'neutral';
  prominent?: never;
  /** The theme color of a neutral banner. Defaults to `primary`. */
  themeColor?: BannerThemeColor;
};

type NeutralCustomColorProps = BannerCustomColors & {
  variant?: 'neutral';
  prominent?: never;
  themeColor?: never;
};

// A spinner icon would show the loading state without the label that loading gives it, and without following any
// later change to how a banner shows that it is loading, so Banner only takes loading for it.
export type BannerIconName = Exclude<IconName, 'spinner' | 'fa fa-spinner'>;

type IconProps = {
  /**
   * The icon shown beside the title. Defaults to the severity's icon. Without an icon, and when not loading, the banner
   * shows no icon tile. To show that the banner is loading, set `loading`: a spinner isn't accepted here.
   */
  icon?: BannerIconName;
};

export type BannerProps = Omit<
  AbstractBannerProps,
  DerivedProps | 'icon' | 'bottomSpacing' | 'topSpacing' | 'closeLabel'
> &
  IconProps &
  (SeverityProps | NeutralThemeColorProps | NeutralCustomColorProps);

/**
 * A banner displays a message with an optional title, optional content, an optional action and an optional dismiss
 * control. Without a title, it shows only its content, for a message such as an announcement written in markdown.
 * `variant` sets what kind of message it is: a severity for a status message, or `neutral` (the default) for any other
 * message. A neutral banner takes a `themeColor`, or, as an escape hatch, all four custom colors.
 *
 * `action` is for a single Button or LinkButton. So that existing callers keep working, a Button or LinkButton in
 * `action`, at any depth, is rendered as a BannerActionButton in the banner's colors. A destructive one stays a
 * destructive Button or LinkButton, at the same size. A BannerActionButton in the content is given the banner's colors
 * too.
 *
 * @beta
 */
export const Banner = React.forwardRef<HTMLDivElement, BannerProps>(
  (
    {
      variant = 'neutral',
      prominent,
      themeColor,
      backgroundColor,
      borderColor,
      iconColor,
      textColor,
      role,
      icon,
      action,
      children,
      ...restProps
    },
    ref
  ) => {
    const theme = useTheme2();
    const severity = variant === 'neutral' ? undefined : variant;
    const customColors =
      backgroundColor !== undefined && borderColor !== undefined && iconColor !== undefined && textColor !== undefined
        ? { backgroundColor, borderColor, iconColor, textColor }
        : undefined;
    const { actionColor: fillColor, ...colors } = getBannerColors(
      theme,
      severity ? { severity, prominent } : { themeColor, customColors }
    );
    // An action button's label takes the banner's background, so that it reads as cut out of the banner, unless the
    // colors set their own. The classic themes' banner backgrounds are translucent, so the label takes an opaque
    // version of it.
    const label = fillColor.textColor ?? getOpaqueBackgroundColor(theme, colors.backgroundColor);
    // A prominent banner's own hover colors apply only where the label is the saturated background. Where the colors
    // set their own label, the button's hover moves the fill away from that label instead.
    const actionColor = {
      ...fillColor,
      textColor: label,
      hoverColors:
        colors.saturated && fillColor.customColor && !fillColor.textColor
          ? getSaturatedActionHoverColors(fillColor.customColor, label)
          : undefined,
    };

    return (
      <AbstractBanner
        ref={ref}
        role={role ?? (severity ? rolesBySeverity[severity] : undefined)}
        icon={icon ?? (severity ? getIconFromSeverity(severity) : undefined)}
        dataTestId={severity ? selectors.components.Alert.alertV2(severity) : selectors.components.Banner.container}
        // A severity's fill doesn't contrast with the saturated background of the same severity, so a
        // prominent banner replaces an action button's own colors.
        action={restyleAction(action, actionColor, Boolean(severity && prominent))}
        {...colors}
        {...restProps}
      >
        {recolorContentButtons(children, actionColor)}
      </AbstractBanner>
    );
  }
);

Banner.displayName = 'Banner';
