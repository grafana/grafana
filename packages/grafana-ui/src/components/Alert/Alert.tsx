import { type HTMLAttributes, type ReactNode } from 'react';
import * as React from 'react';

import { t } from '@grafana/i18n';

import { Banner } from '../Banner/Banner';
import { type BannerSeverity } from '../Banner/types';

export type AlertVariant = BannerSeverity;

export interface Props extends HTMLAttributes<HTMLDivElement> {
  title: string;
  /** On click handler for alert button, mostly used for dismissing the alert */
  onRemove?: (event: React.MouseEvent) => void;
  severity?: AlertVariant;
  children?: ReactNode;
  elevated?: boolean;
  buttonContent?: React.ReactNode | string;
  /** Space below the alert, in theme spacing units. Defaults to 2. */
  bottomSpacing?: number;
  /** Space above the alert, in theme spacing units. Defaults to 0. */
  topSpacing?: number;
  /**
   * The alert's action, rendered beside the dismiss control. It is restyled as Banner restyles its action, so that an
   * Alert looks the same as a Banner: a Button or LinkButton becomes a solid BannerActionButton in the alert's colors,
   * and its variant, fill, size, fullWidth and className are ignored. A destructive one stays destructive.
   */
  action?: ReactNode;
}

/**
 * An alert displays an important message in a way that attracts the user's attention without interrupting the user's task.
 *
 * @deprecated Use `Banner` instead: `<Banner variant={severity}>`. Alert will be removed in a future major release of
 * Grafana UI. Alert renders a Banner with the same props, with `severity` (default `error`) as `variant`.
 *
 * https://developers.grafana.com/ui/latest/index.html?path=/docs/information-banner--docs
 */
export const Alert = React.forwardRef<HTMLDivElement, Props>(
  ({ severity = 'error', bottomSpacing = 2, ...restProps }, ref) => {
    // Banner's props leave out the spacing props and the close label, so that only Alert has them. A spread isn't
    // checked for excess props, so it passes them on to AbstractBanner, which sets the spacing as the margin of the
    // element that also takes className, as Alert did before it rendered a Banner, and keeps Alert's close label of
    // "Close alert".
    const alertOnlyProps = { bottomSpacing, closeLabel: t('grafana-ui.alert.close-button', 'Close alert') };
    return <Banner ref={ref} variant={severity} {...alertOnlyProps} {...restProps} />;
  }
);

Alert.displayName = 'Alert';
