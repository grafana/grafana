import { css, cx } from '@emotion/css';
import { type ReactElement } from 'react';

import { useTheme2 } from '../../themes/ThemeContext';
import { AbstractButton, type AbstractButtonProps } from '../AbstractButton/AbstractButton';
import { type BannerSeverity } from '../Banner/types';

import { getStyles } from './BannerActionButton.styles';

// Omit does not distribute over a union, and would collapse the button and anchor forms into one.
type DistributiveOmit<T, K extends PropertyKey> = T extends unknown ? Omit<T, K> : never;

type ColorProps =
  | {
      /** Fills the button with the text color of this severity, which is the icon color of a banner of that severity. */
      severity?: BannerSeverity;
      customColor?: never;
    }
  | {
      /**
       * Fills the button with this color, for a banner whose colors are not a severity's. The hover fill is derived from
       * it.
       */
      customColor: string;
      severity?: never;
    };

export type BannerActionButtonProps = DistributiveOmit<
  AbstractButtonProps,
  'className' | 'iconSize' | 'iconClassName' | 'contentClassName'
> &
  ColorProps;

type InternalProps = {
  /**
   * Internal to Banner, which sets it to its own background, so that the label matches the banner. A prominent banner
   * in light themes with the visual refresh sets it to its severity's subtle background instead, the label of its
   * severity-colored fill. Without it, the label is black or white, whichever contrasts more with the fill, as the
   * button can't know the background it sits on.
   */
  textColor?: string;
  /**
   * Internal to Banner, which sets both for a prominent banner's buttons, except in light themes with the visual
   * refresh. They replace the button's own hover, which moves the fill away from the label: a prominent banner's fill
   * is its text color, which is often black or white already, so it would not change. Banner tints the fill towards its
   * background and moves the label away from the fill.
   */
  hoverColors?: { background: string; text: string };
};

const BannerActionButtonWithInternalProps = ({
  severity,
  customColor,
  textColor,
  hoverColors,
  ...props
}: BannerActionButtonProps & InternalProps) => {
  const theme = useTheme2();
  const styles = getStyles(theme, !props.children, severity, customColor, textColor, hoverColors);

  // A disabled anchor is still clickable, so it also has to ignore pointer events.
  const disabledClassName = props.as === 'a' ? css(styles.disabled, { pointerEvents: 'none' }) : styles.disabled;

  return (
    <AbstractButton
      {...props}
      className={cx(styles.button, { [disabledClassName]: props.disabled })}
      iconSize="md"
      iconClassName={styles.icon}
      contentClassName={styles.content}
    />
  );
};

BannerActionButtonWithInternalProps.displayName = 'BannerActionButton';

/**
 * The action button of a banner: a solid button, like a primary Button, filled with a severity's color or a custom
 * color. With neither, it's filled black in light themes and white in dark themes, for a saturated background. Its
 * styles are its own, so that they can change without affecting Button.
 *
 * @beta
 */
export const BannerActionButton: (props: BannerActionButtonProps) => ReactElement = BannerActionButtonWithInternalProps;
