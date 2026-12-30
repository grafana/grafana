import { useTheme2 } from '../../themes/ThemeContext';
import { AbstractButton, type AbstractButtonProps } from '../AbstractButton/AbstractButton';

import { getStyles } from './BannerDismissButton.styles';

// The dismiss button always takes an onClick handler and is never disabled, so its props are AbstractButton's button
// form without `as` or `disabled`.
type AbstractButtonElementProps = Extract<AbstractButtonProps, { as?: 'button' }>;

export type BannerDismissButtonProps = Omit<
  AbstractButtonElementProps,
  'as' | 'disabled' | 'className' | 'iconSize' | 'iconClassName' | 'contentClassName'
> & {
  /** Color of the button's outline, text and icon. The hover colors are derived from it. */
  color: string;
  /**
   * The banner's background is saturated, such as a prominent banner's: on hover the background darkens behind a light
   * color and lightens behind a dark one, instead of taking a tint of the color.
   */
  saturated?: boolean;
};

/**
 * The text dismiss button of a Banner. It is styled like a medium outline Button, beside the banner's solid action
 * button, but takes its color as a prop and has no other appearance options. Its styles are its own, so that they can
 * change without affecting Button.
 *
 * @internal
 */
export const BannerDismissButton = ({ color, saturated, ...props }: BannerDismissButtonProps) => {
  const theme = useTheme2();
  const styles = getStyles(theme, color, saturated, !props.children);

  return (
    <AbstractButton
      {...props}
      className={styles.button}
      iconSize="md"
      iconClassName={styles.icon}
      contentClassName={styles.content}
      as="button"
    />
  );
};

BannerDismissButton.displayName = 'BannerDismissButton';
