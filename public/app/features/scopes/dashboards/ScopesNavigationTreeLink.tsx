import { css, cx } from '@emotion/css';
import { useMemo } from 'react';
import { Link, useLocation } from 'react-router-dom-v5-compat';

import { type GrafanaTheme2, type IconName, locationUtil, type UrlQueryMap, urlUtil } from '@grafana/data';
import { locationService } from '@grafana/runtime';
import { useFlagGrafanaVisualDesignRefresh } from '@grafana/runtime/internal';
import { Icon, useStyles2 } from '@grafana/ui';
import {
  HOSTED_TRACES_APP_ID,
  LOGS_DRILLDOWN_APP_ID,
  METRICS_DRILLDOWN_APP_ID,
  PYROSCOPE_APP_ID,
} from 'app/core/appPluginIds';

import { useScopesServices } from '../ScopesContextProvider';
import { useScopeActions } from '../selector/useScopeActions';

import { isCurrentPath, normalizePath, serializeFolderPath } from './scopeNavgiationUtils';

export interface ScopesNavigationTreeLinkProps {
  subScope?: string;
  to: string;
  title: string;
  id: string;
  subScopePath?: string[];
  /** Called after a click is handled, e.g. so an overlay nav menu can close itself on navigation. */
  onNavigate?: () => void;
  /** Whether this link is rendered inside the mega menu section rather than the legacy standalone
   * docked drawer. Gates the color styles that match the regular mega-menu nav items, so the old
   * drawer (which renders this same component) keeps its original, unstyled look. */
  megaMenuStyle?: boolean;
}

export function ScopesNavigationTreeLink({
  subScope,
  to,
  title,
  id,
  subScopePath,
  onNavigate,
  megaMenuStyle,
}: ScopesNavigationTreeLinkProps) {
  const visualRefreshEnabled = useFlagGrafanaVisualDesignRefresh();
  const styles = useStyles2(getStyles, megaMenuStyle, visualRefreshEnabled);
  const linkIcon = useMemo(() => getLinkIcon(to), [to]);
  const locPathname = useLocation().pathname;
  const services = useScopesServices();
  const { getAppliedScopes, changeScopes } = useScopeActions();
  // Ignore query params
  const isCurrent = isCurrentPath(locPathname, to);

  const handleClick = async (e: React.MouseEvent<HTMLAnchorElement>) => {
    if (subScope) {
      e.preventDefault(); // Prevent default Link navigation

      // Set current scope to navigation scope and subScope to scope
      const currentScope = getAppliedScopes()[0]?.scopeId;
      const currentNavigationScope = services?.scopesDashboardsService?.state.navigationScope;

      // Parse the URL to extract path and existing query params
      const url = new URL(to, window.location.origin);
      const pathname = url.pathname;
      const searchParams = new URLSearchParams(url.search);
      if (!currentNavigationScope && currentScope) {
        searchParams.set('navigation_scope', currentScope);
        await services?.scopesDashboardsService?.setNavigationScope(
          currentScope,
          undefined,
          subScopePath && subScopePath.length > 0 ? subScopePath : undefined
        );
      }

      // Update query params with the new subScope
      searchParams.set('scopes', subScope);

      // Set nav_scope_path to the subScopePath
      searchParams.set('nav_scope_path', subScopePath ? serializeFolderPath(subScopePath) : '');
      // Remove scope_node and scope_parent since we're changing to a subScope
      searchParams.delete('scope_node');
      searchParams.delete('scope_parent');

      // Convert URLSearchParams to query map object for urlUtil.renderUrl
      const queryMap: UrlQueryMap = {};
      searchParams.forEach((value, key) => {
        queryMap[key] = value;
      });

      // Build the new URL safely using urlUtil.renderUrl
      const newUrl = urlUtil.renderUrl(pathname, queryMap);

      // Change scopes first (this updates the state)
      changeScopes([subScope], { redirect: false });

      // Then navigate to the URL with updated query params
      locationService.push(newUrl);
    }

    onNavigate?.();
  };

  return (
    <Link
      to={to}
      aria-current={isCurrent ? 'page' : undefined}
      className={cx(styles.container, isCurrent && styles.current)}
      data-testid={`scopes-dashboards-${id}`}
      onClick={handleClick}
      role="treeitem"
      key={id}
    >
      <Icon name={linkIcon} className={styles.icon} /> {title}
    </Link>
  );
}

function getLinkIcon(to: string) {
  // Check for external links before stripping base (stripBaseFromUrl removes http:// for same-origin URLs)
  if (to.startsWith('http')) {
    return 'external-link-alt';
  }

  // Strip base URL and normalize path (remove query params and hash)
  const baseStripped = locationUtil.stripBaseFromUrl(to);
  const normalizedPath = normalizePath(baseStripped);

  // Check for dashboard paths with startsWith (e.g., /d/dashboard-id)
  if (normalizedPath.startsWith('/d')) {
    return 'apps';
  }

  // Use direct Map lookup for exact path matches
  return linkMap.get(normalizedPath) ?? 'link';
}

const linkMap = new Map<string, IconName>([
  ['/explore/metrics', 'drilldown'],
  [`/a/${METRICS_DRILLDOWN_APP_ID}`, 'drilldown'],
  [`/a/${LOGS_DRILLDOWN_APP_ID}`, 'drilldown'],
  [`/a/${HOSTED_TRACES_APP_ID}`, 'drilldown'],
  [`/a/${PYROSCOPE_APP_ID}`, 'drilldown'],
]);

const getStyles = (theme: GrafanaTheme2, megaMenuStyle?: boolean, visualRefreshEnabled?: boolean) => {
  return {
    container: css({
      display: 'flex',
      alignItems: 'center',
      gap: theme.spacing(1),
      padding: theme.spacing(0.75, 0),
      textAlign: 'left',
      paddingLeft: theme.spacing(1),
      // Matches the regular nav items' base (non-active) text color (MegaMenuItemText.tsx) -
      // independent of the visualRefreshEnabled accent styling below, same as the nav items. Only
      // applied inside the mega menu section - the legacy standalone drawer keeps its original,
      // unstyled look.
      color: megaMenuStyle ? theme.colors.text.secondary : undefined,

      wordBreak: 'break-word',

      '&:hover, &:focus': css({
        textDecoration: 'underline',
        // Matches the regular nav items' hover/focus background (MegaMenuItemText.tsx's `hoverable`),
        // mega-menu-only like the rest of these color overrides.
        ...(megaMenuStyle && {
          backgroundColor: theme.colors.action.hover,
          color: theme.colors.text.primary,
        }),
      }),
    }),
    // Matches the regular nav items' icon tint (MegaMenuItem.tsx) so this tree's links read as part
    // of the same nav rather than a visually distinct drawer transplant. Mega-menu-only.
    icon: css({
      color: megaMenuStyle && visualRefreshEnabled ? theme.colors.accent.text : undefined,
    }),
    // Matches the regular nav items' active-row treatment (MegaMenuItemText.tsx) for the same reason.
    // Mega-menu-only: the legacy drawer keeps its original highlight below.
    current: !megaMenuStyle
      ? css({
          position: 'relative',
          background: theme.colors.action.selected,
          borderRadius: `0 ${theme.shape.radius.default} ${theme.shape.radius.default} 0`,
          '&::before': {
            backgroundImage: theme.colors.gradients.brandVertical,
            borderRadius: theme.shape.radius.default,
            content: '" "',
            display: 'block',
            height: '100%',
            position: 'absolute',
            width: theme.spacing(0.5),
            top: 0,
            left: 0,
          },
        })
      : visualRefreshEnabled
        ? css({
            color: theme.colors.accent.text,
            backgroundColor: theme.colors.accent.subtleBackground,
            borderRadius: theme.shape.radius.default,
            // `container`'s own `&:hover, &:focus` rule has equal specificity and is declared later
            // in this same stylesheet, so without re-asserting these here on hover/focus it wins and
            // replaces the active row's highlight with the plain hover treatment.
            '&:hover, &:focus': {
              color: theme.colors.accent.textEmphasis,
              backgroundColor: theme.colors.accent.subtleBackground,
            },
          })
        : css({
            position: 'relative',
            color: theme.colors.text.primary,
            background: theme.colors.action.selected,
            borderRadius: `0 ${theme.shape.radius.default} ${theme.shape.radius.default} 0`,
            // Matches MegaMenuItemText.tsx's `wrapperActiveOld` exactly (width + translateX), rather
            // than the plain left-aligned bar the legacy drawer above uses.
            '&::before': {
              backgroundImage: theme.colors.gradients.brandVertical,
              borderRadius: theme.shape.radius.default,
              content: '" "',
              display: 'block',
              height: '100%',
              position: 'absolute',
              transform: 'translateX(-50%)',
              width: theme.spacing(0.25),
              top: 0,
              left: 0,
            },
            // See the visualRefresh branch above - same reason.
            '&:hover, &:focus': {
              color: theme.colors.text.primary,
              background: theme.colors.action.selected,
            },
          }),
  };
};
