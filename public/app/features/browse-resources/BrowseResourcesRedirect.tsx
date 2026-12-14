import { type ReactNode, useState } from 'react';
import { Navigate, useLocation } from 'react-router-dom-v5-compat';

import { Trans, t } from '@grafana/i18n';
import { config, reportInteraction } from '@grafana/runtime';
import { useFlagDashboardNotebooks, useFlagGrafanaBrowseResourcesRedirect } from '@grafana/runtime/internal';
import { Banner, Box, Stack, TextLink } from '@grafana/ui';
import { BROWSE_RESOURCES_APP_ID } from 'app/core/appPluginIds';
import { pluginPageId, withAppSubUrl } from 'app/core/navtree/utils';
import { NOTEBOOKS_BASE_URL } from 'app/features/notebook/urls';
import { useSelector } from 'app/types/store';

const resourcesPath = `/a/${BROWSE_RESOURCES_APP_ID}/resources`;
const feedbackUrl =
  'https://docs.google.com/forms/d/e/1FAIpQLSfPLxaENjtUGv2-d7Eb2R-DsT-YDquEs4EzmKM3GvuMdKQC0A/viewform';
const lists = {
  dashboards: { path: '/dashboards', type: 'dashboard' },
  notebooks: { path: NOTEBOOKS_BASE_URL, type: 'notebook' },
};

type List = keyof typeof lists;

function preferenceKey(from: List) {
  return `grafana.browseResourcesRedirect.${from}`;
}

function getPreference(from: List) {
  try {
    return window.sessionStorage.getItem(preferenceKey(from));
  } catch {
    return null;
  }
}

function rememberPreference(from: List, preference: 'dismissed' | 'classic') {
  try {
    window.sessionStorage.setItem(preferenceKey(from), preference);
  } catch {
    // The close button and classic URL still work for this visit if storage is blocked.
  }
}

export function BrowseResourcesRedirect({ from, children }: { from: List; children: ReactNode }) {
  const enabled = useFlagGrafanaBrowseResourcesRedirect();
  const notebooksEnabled = useFlagDashboardNotebooks();
  const appUrl = useSelector((state) => state.navIndex[pluginPageId(BROWSE_RESOURCES_APP_ID)]?.url);
  const { search, hash } = useLocation();
  // Rotating a phone or resizing a window should never navigate away from an open list.
  const [isMobile] = useState(() => window.innerWidth < config.theme2.breakpoints.values.md);

  if (
    !enabled ||
    isMobile ||
    appUrl !== withAppSubUrl(resourcesPath) ||
    (from === 'notebooks' && !notebooksEnabled) ||
    getPreference(from) === 'classic'
  ) {
    return children;
  }

  // A saved search, Starred, or a link back to the original list needs the original page.
  const params = new URLSearchParams(search);
  if (hash || Array.from(params.keys()).some((key) => key !== 'orgId')) {
    return children;
  }

  params.set('type', lists[from].type);
  params.set('redirectedFrom', from);
  return <Navigate replace to={{ pathname: resourcesPath, search: params.toString() }} />;
}

export function BrowseResourcesNotice() {
  const enabled = useFlagGrafanaBrowseResourcesRedirect();
  const { pathname, search } = useLocation();
  const [dismissed, setDismissed] = useState(false);
  const params = new URLSearchParams(search);
  const from = params.get('redirectedFrom');

  if (
    !enabled ||
    dismissed ||
    pathname !== resourcesPath ||
    (from !== 'dashboards' && from !== 'notebooks') ||
    getPreference(from)
  ) {
    return null;
  }

  const original = new URLSearchParams({ browse: 'classic' });
  const orgId = params.get('orgId');
  if (orgId) {
    original.set('orgId', orgId);
  }

  return (
    // Banner grows to fill its flex parent. Keep the remaining height for the resource list.
    <Box shrink={0} marginX={0.5} marginBottom={0.5}>
      <Banner
        variant="info"
        onRemove={() => {
          rememberPreference(from, 'dismissed');
          setDismissed(true);
        }}
      >
        <Stack wrap="wrap" alignItems="center" columnGap={2} rowGap={0.5}>
          {from === 'dashboards'
            ? t('browse-resources.redirect.dashboards', 'Dashboards now open in Resources.')
            : t('browse-resources.redirect.notebooks', 'Notebooks now open in Resources.')}
          <TextLink
            href={`${lists[from].path}?${original}`}
            onClick={() => {
              rememberPreference(from, 'classic');
              reportInteraction('grafana_resources_redirect_return_clicked', { from });
            }}
          >
            <Trans i18nKey="browse-resources.redirect.classic">Use classic view</Trans>
          </TextLink>
          <TextLink href={feedbackUrl} external>
            <Trans i18nKey="browse-resources.redirect.feedback">Give feedback</Trans>
          </TextLink>
        </Stack>
      </Banner>
    </Box>
  );
}
