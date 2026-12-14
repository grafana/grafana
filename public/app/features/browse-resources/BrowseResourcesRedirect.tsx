import { type ReactNode, useEffect, useRef, useState } from 'react';
import { Link, Navigate, useLocation } from 'react-router-dom-v5-compat';

import { Trans, t } from '@grafana/i18n';
import { config, reportInteraction } from '@grafana/runtime';
import { useFlagDashboardNotebooks, useFlagGrafanaBrowseResourcesRedirect } from '@grafana/runtime/internal';
import { Box, Button, IconButton, Stack, Text, TextLink } from '@grafana/ui';
import { BROWSE_RESOURCES_APP_ID } from 'app/core/appPluginIds';
import { pluginPageId, withAppSubUrl } from 'app/core/navtree/utils';
import { canReadNotebooks } from 'app/features/notebook/permissions';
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

type Preference = List | 'feedback';

function preferenceKey(from: Preference) {
  return `grafana.browseResourcesRedirect.${from}`;
}

function getPreference(from: Preference) {
  try {
    return window.sessionStorage.getItem(preferenceKey(from));
  } catch {
    return null;
  }
}

function rememberPreference(from: Preference, preference: 'dismissed' | 'classic' | 'shown') {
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
  const { search, hash, state } = useLocation();
  // Rotating a phone or resizing a window should never navigate away from an open list.
  const [isMobile] = useState(() => window.innerWidth < config.theme2.breakpoints.values.md);

  if (!enabled || isMobile || appUrl !== withAppSubUrl(resourcesPath) || (from === 'notebooks' && !notebooksEnabled)) {
    return children;
  }

  // A saved search, Starred, or a link back to the original list needs the original page.
  const params = new URLSearchParams(search);
  if (params.get('browse') === 'classic' && state?.browseResourcesReturn === from) {
    return (
      <>
        <ReturnFeedback from={from} />
        {children}
      </>
    );
  }

  if (getPreference(from) === 'classic' || hash || Array.from(params.keys()).some((key) => key !== 'orgId')) {
    return children;
  }

  params.set('type', lists[from].type);
  params.set('redirectedFrom', from);
  return <RedirectToResources from={from} search={params.toString()} />;
}

function RedirectToResources({ from, search }: { from: List; search: string }) {
  const reported = useRef(false);
  useEffect(() => {
    if (!reported.current) {
      reported.current = true;
      reportInteraction('grafana_resources_redirect_started', { from });
    }
  }, [from]);

  return <Navigate replace to={{ pathname: resourcesPath, search }} />;
}

export function BrowseResourcesNotice() {
  const enabled = useFlagGrafanaBrowseResourcesRedirect();
  const { pathname, search } = useLocation();
  const notebooksEnabled = useFlagDashboardNotebooks();
  const [dismissed, setDismissed] = useState<List>();
  const params = new URLSearchParams(search);
  const from = params.get('redirectedFrom');

  if (!enabled || pathname !== resourcesPath || (from !== 'dashboards' && from !== 'notebooks')) {
    return null;
  }

  // On All and other types, keep an explicitly named way back to the starting list.
  const type = params.get('type');
  const target = type === 'dashboard' ? 'dashboards' : type === 'notebook' ? 'notebooks' : from;
  const canReturn = target === 'dashboards' || (notebooksEnabled && canReadNotebooks());
  const original = new URLSearchParams({ browse: 'classic' });
  const orgId = params.get('orgId');
  if (orgId) {
    original.set('orgId', orgId);
  }

  return (
    <Box shrink={0} paddingX={2} paddingY={0.5}>
      <Stack alignItems="center" wrap="wrap" columnGap={2} rowGap={0.5}>
        {type && dismissed !== from && !getPreference(from) && (
          <Stack alignItems="center">
            <Text color="secondary">
              <Trans i18nKey="browse-resources.redirect.tip">Use the All tab to search across resource types.</Trans>
            </Text>
            <IconButton
              name="times"
              aria-label={t('browse-resources.redirect.dismiss', 'Dismiss tip')}
              onClick={() => {
                rememberPreference(from, 'dismissed');
                setDismissed(from);
              }}
            />
          </Stack>
        )}
        <Box grow={1} />
        <TextLink href={feedbackUrl} external>
          <Trans i18nKey="browse-resources.redirect.feedback">Give feedback</Trans>
        </TextLink>
        {canReturn && (
          <Link
            to={`${lists[target].path}?${original}`}
            state={{ browseResourcesReturn: target }}
            onClick={(event) => {
              if (event.metaKey || event.ctrlKey || event.shiftKey || event.altKey) {
                return;
              }
              rememberPreference(target, 'classic');
              reportInteraction('grafana_resources_redirect_return_clicked', { from, target });
            }}
          >
            <Text color="link">
              {target === 'dashboards'
                ? t('browse-resources.redirect.classic-dashboards', 'Classic dashboards')
                : t('browse-resources.redirect.classic-notebooks', 'Classic notebooks')}
            </Text>
          </Link>
        )}
      </Stack>
    </Box>
  );
}

function ReturnFeedback({ from }: { from: List }) {
  const [visible, setVisible] = useState(() => !getPreference('feedback'));
  const reported = useRef(false);

  useEffect(() => {
    if (visible && !reported.current) {
      reported.current = true;
      rememberPreference('feedback', 'shown');
      reportInteraction('grafana_resources_redirect_feedback_shown', { from });
    }
  }, [from, visible]);

  if (!visible) {
    return null;
  }

  const reasons = {
    missing_feature: t('browse-resources.feedback.missing', 'Missing feature'),
    hard_to_find: t('browse-resources.feedback.find', 'Couldn’t find something'),
    slow: t('browse-resources.feedback.slow', 'Too slow'),
    prefer_classic: t('browse-resources.feedback.layout', 'Prefer classic'),
    other: t('browse-resources.feedback.other', 'Other'),
  };

  return (
    <Box shrink={0} paddingX={2} paddingY={1}>
      <Stack alignItems="center" wrap="wrap" gap={1}>
        <Text weight="medium">
          <Trans i18nKey="browse-resources.feedback.question">Why did you switch back?</Trans>
        </Text>
        {Object.entries(reasons).map(([reason, label]) => (
          <Button
            key={reason}
            size="sm"
            variant="secondary"
            onClick={() => {
              setVisible(false);
              reportInteraction('grafana_resources_redirect_feedback_submitted', { from, reason });
            }}
          >
            {label}
          </Button>
        ))}
        <IconButton
          name="times"
          aria-label={t('browse-resources.feedback.dismiss', 'Dismiss question')}
          onClick={() => setVisible(false)}
        />
      </Stack>
    </Box>
  );
}
