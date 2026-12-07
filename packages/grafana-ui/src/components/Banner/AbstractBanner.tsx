import { cx } from '@emotion/css';
import { type AriaRole, type HTMLAttributes, type ReactNode, useId, useMemo } from 'react';
import * as React from 'react';

import { t } from '@grafana/i18n';

import { useStyles2, useTheme2 } from '../../themes/ThemeContext';
import { type IconName } from '../../types/icon';
import { Icon } from '../Icon/Icon';
import { IconButton } from '../IconButton/IconButton';
import { Box } from '../Layout/Box/Box';
import { Stack } from '../Layout/Stack/Stack';
import { Spinner } from '../Spinner/Spinner';
import { Text } from '../Text/Text';

import { getOpaqueBackgroundColor, getStyles } from './AbstractBanner.styles';
import { BannerDismissButton } from './BannerDismissButton';

export interface AbstractBannerProps extends HTMLAttributes<HTMLDivElement> {
  /**
   * The banner's heading. Also its accessible name unless `aria-label` is set. Without a title, or with an empty one,
   * the banner shows only its content, with no title element.
   */
  title?: string;
  /**
   * The ARIA role of the banner. `alert` and `status` are live regions. Use `alert` for urgent messages: screen readers
   * announce it as soon as the banner appears. Use `status` for advisory ones: screen readers announce it reliably only
   * when its content changes after the banner appears, not when the banner appears with its content. Without a role,
   * the banner is a section landmark named by its title or `aria-label`, and isn't announced, which suits a promotional
   * banner. Without a role, a title or an `aria-label`, it has no name, so it isn't a landmark.
   */
  role?: AriaRole;
  /**
   * The icon shown beside the title. Without an icon, and when not loading, the banner shows no icon tile. To show that
   * the banner is loading, set `loading` instead of passing `spinner`.
   */
  icon?: IconName;
  /**
   * Replaces the icon with a spinner of the same size and color, labelled "Loading" for screen readers. The dismiss
   * control stays, so the user can still dismiss the banner while it loads. Use this, not `icon="spinner"`, so that the
   * spinner is labelled, and so that the loading state is described by what it means rather than by how it looks.
   */
  loading?: boolean;
  /** Reduces the banner's padding to 4px top and bottom and 12px left and right, for a shorter banner. */
  compact?: boolean;
  /** Fill color of the banner. */
  backgroundColor: string;
  /** Color of the banner's 1px edge. */
  borderColor: string;
  /** Color of the icon. */
  iconColor: string;
  /** Color of the title and supporting text. */
  textColor: string;
  /**
   * Fill of the icon tile and of the dismiss X's hover state. Defaults to the background mixed with 6% of the icon
   * color.
   */
  emphasisColor?: string;
  /** Color of the dismiss X icon. Defaults to the secondary IconButton color. */
  dismissIconColor?: string;
  /** Fill of the text dismiss button that wraps `buttonContent`. Defaults to `iconColor`. */
  dismissButtonBackgroundColor?: string;
  /**
   * Text color of the text dismiss button that wraps `buttonContent`. Defaults to `backgroundColor` in the refresh
   * themes, and to an opaque version of it in the others, whose banner backgrounds are translucent.
   */
  dismissButtonTextColor?: string;
  /**
   * Test id applied to the banner's inner container. A `data-testid` passed as an HTML attribute goes on the outer
   * element.
   */
  dataTestId?: string;
  /** Click handler for the dismiss button. Renders an X icon button, or a text button when `buttonContent` is set. */
  onRemove?: (event: React.MouseEvent) => void;
  /** Supporting detail shown beneath the title. */
  children?: ReactNode;
  /** Lifts the banner onto a floating surface with a shadow, for example when it is used as a toast. */
  elevated?: boolean;
  /**
   * Replaces the X icon with a text dismiss button, and requires `onRemove`. The content is wrapped in a
   * `BannerDismissButton` that calls `onRemove`, colored with `dismissButtonBackgroundColor` and
   * `dismissButtonTextColor`.
   */
  buttonContent?: React.ReactNode | string;
  /**
   * Space below the banner, in theme spacing units. Defaults to 0. Only Alert sets it: Banner's props leave it out.
   *
   * @deprecated Kept only for Alert, and removed with it in a future major release of Grafana UI.
   */
  bottomSpacing?: number;
  /**
   * Space above the banner, in theme spacing units. Defaults to 0. Only Alert sets it: Banner's props leave it out.
   *
   * @deprecated Kept only for Alert, and removed with it in a future major release of Grafana UI.
   */
  topSpacing?: number;
  /**
   * The accessible label of the dismiss X icon. Defaults to "Close banner". Only Alert sets it, to keep "Close alert":
   * Banner's props leave it out.
   *
   * @deprecated Kept only for Alert, and removed with it in a future major release of Grafana UI.
   */
  closeLabel?: string;
  /**
   * The banner's one action, rendered in its button area beside the dismiss control: a single `Button` or
   * `LinkButton`, which may be wrapped, for example in a `Tooltip`. Don't pass several buttons or other content here.
   */
  action?: ReactNode;
}

/**
 * A banner displays a message in a prominent, full-width way.
 */
export const AbstractBanner = React.forwardRef<HTMLDivElement, AbstractBannerProps>(
  (
    {
      title,
      role,
      icon,
      loading,
      compact,
      backgroundColor,
      borderColor,
      iconColor,
      textColor,
      emphasisColor,
      dismissIconColor,
      dismissButtonBackgroundColor,
      dismissButtonTextColor,
      dataTestId,
      onRemove,
      children,
      buttonContent,
      elevated,
      bottomSpacing,
      topSpacing,
      closeLabel: closeLabelProp,
      className,
      action,
      ...restProps
    },
    ref
  ) => {
    const theme = useTheme2();
    const visualRefreshEnabled = theme.flags.visualDesignRefresh;
    const iconSize = visualRefreshEnabled ? 'lg' : 'xl';
    const showDismissButton = Boolean(onRemove) && Boolean(buttonContent);
    const showDismissIcon = Boolean(onRemove) && !buttonContent;
    // useStyles2 caches getStyles by the identity of its arguments, so the options object only changes when a value
    // does.
    const styleOptions = useMemo(
      () => ({
        backgroundColor,
        borderColor,
        iconColor,
        textColor,
        emphasisColor,
        dismissIconColor,
        elevated,
        bottomSpacing,
        topSpacing,
        hasDismissIcon: showDismissIcon,
        compact,
      }),
      [
        backgroundColor,
        borderColor,
        iconColor,
        textColor,
        emphasisColor,
        dismissIconColor,
        elevated,
        bottomSpacing,
        topSpacing,
        showDismissIcon,
        compact,
      ]
    );
    const styles = useStyles2(getStyles, styleOptions);
    const titleId = useId();
    const { 'aria-label': ariaLabelProp, ...wrapperProps } = restProps;
    // With a role, the banner is a live region named by its title. Without one, its container is a section landmark
    // named by the title, so that it is listed with the page's landmarks but not announced when it appears. An
    // aria-labelledby that points at no element would leave the section unnamed anyway, so it is only set with a title.
    const Container = role ? 'div' : 'section';
    const containerLabelProps = role
      ? {}
      : ariaLabelProp
        ? { 'aria-label': ariaLabelProp }
        : title
          ? { 'aria-labelledby': titleId }
          : {};

    const closeLabel = closeLabelProp ?? t('grafana-ui.banner.close-button', 'Close banner');

    return (
      <div
        ref={ref}
        className={cx(styles.wrapper, className)}
        role={role}
        aria-label={role ? ariaLabelProp || title || undefined : undefined}
        {...wrapperProps}
      >
        <Container className={styles.container} data-testid={dataTestId} {...containerLabelProps}>
          {(icon || loading) && (
            <Box display="flex" paddingY={0.5}>
              <div className={styles.iconBox}>
                {loading ? (
                  <Spinner inline size={iconSize} iconClassName={styles.icon} />
                ) : (
                  icon && <Icon size={iconSize} name={icon} className={styles.icon} />
                )}
              </div>
            </Box>
          )}

          <Stack alignItems="center" flex={1} wrap="wrap" columnGap={1} rowGap={0}>
            <Box flex={1} minWidth="50%">
              {title && (
                <Text weight="medium">
                  <span id={titleId} className={styles.title}>
                    {title}
                  </span>
                </Text>
              )}
              {children && <div className={styles.content}>{children}</div>}
            </Box>
            <Stack alignItems="center" wrap="wrap">
              {action}
              {showDismissButton && (
                <BannerDismissButton
                  backgroundColor={dismissButtonBackgroundColor ?? iconColor}
                  textColor={dismissButtonTextColor ?? getOpaqueBackgroundColor(theme, backgroundColor)}
                  onClick={onRemove}
                >
                  {buttonContent}
                </BannerDismissButton>
              )}
              {showDismissIcon && (
                <IconButton
                  className={styles.dismissButton}
                  aria-label={closeLabel}
                  name="times"
                  size="xl"
                  onClick={onRemove}
                />
              )}
            </Stack>
          </Stack>
        </Container>
      </div>
    );
  }
);

AbstractBanner.displayName = 'AbstractBanner';
