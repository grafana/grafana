import { type ReactNode, useEffect, useRef, useState } from 'react';
import { Link, Navigate, useLocation } from 'react-router-dom-v5-compat';

import { Trans, t } from '@grafana/i18n';
import { config, reportInteraction } from '@grafana/runtime';
import { useFlagDashboardNotebooks, useFlagGrafanaBrowseResourcesRedirect } from '@grafana/runtime/internal';
import { Banner, Box, Button, Stack, Text, TextLink } from '@grafana/ui';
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

  // Keep the notice on the redirect's history entry. Shared URLs and later plugin navigation
  // should not carry the classic links along with them.
  return <Navigate replace to={{ pathname: resourcesPath, search }} state={{ browseResourcesFrom: from }} />;
}

export function BrowseResourcesNotice() {
  const enabled = useFlagGrafanaBrowseResourcesRedirect();
  const { pathname, search, state } = useLocation();
  const notebooksEnabled = useFlagDashboardNotebooks();
  const [dismissedFor, setDismissedFor] = useState<List>();
  const params = new URLSearchParams(search);
  const from: unknown = state?.browseResourcesFrom;

  if (
    !enabled ||
    pathname !== resourcesPath ||
    (from !== 'dashboards' && from !== 'notebooks') ||
    params.get('type') !== lists[from].type ||
    params.has('folder') ||
    params.has('view') ||
    (from === 'notebooks' && (!notebooksEnabled || !canReadNotebooks()))
  ) {
    return null;
  }

  const preference = getPreference(from);
  if (preference === 'classic') {
    return null;
  }
  const collapsed = dismissedFor === from || preference === 'dismissed';
  const original = new URLSearchParams({ browse: 'classic' });
  const orgId = params.get('orgId');
  if (orgId) {
    original.set('orgId', orgId);
  }

  const classicLink = (
    <Link
      to={`${lists[from].path}?${original}`}
      state={{ browseResourcesReturn: from }}
      onClick={(event) => {
        if (event.metaKey || event.ctrlKey || event.shiftKey || event.altKey) {
          return;
        }
        rememberPreference(from, 'classic');
        reportInteraction('grafana_resources_redirect_return_clicked', { from });
      }}
    >
      {collapsed ? (
        <Text color="link" variant="bodySmall">
          <Trans i18nKey="browse-resources.redirect.switch-to-classic">Switch to classic</Trans>
        </Text>
      ) : (
        <Text color="link">
          {from === 'dashboards'
            ? t('browse-resources.redirect.classic-dashboards', 'Classic dashboards')
            : t('browse-resources.redirect.classic-notebooks', 'Classic notebooks')}
        </Text>
      )}
    </Link>
  );

  if (collapsed) {
    return (
      <Box shrink={0} marginX={2} marginBottom={0.5}>
        <Stack justifyContent="flex-end">{classicLink}</Stack>
      </Box>
    );
  }

  return (
    <Box shrink={0} marginX={0.5} marginBottom={0.5}>
      <Banner
        variant="info"
        onRemove={() => {
          rememberPreference(from, 'dismissed');
          setDismissedFor(from);
        }}
      >
        <Stack alignItems="center" wrap="wrap" columnGap={2} rowGap={0.5}>
          {from === 'dashboards'
            ? t('browse-resources.redirect.dashboards', 'Dashboards now open in Resources.')
            : t('browse-resources.redirect.notebooks', 'Notebooks now open in Resources.')}
          {classicLink}
          <TextLink href={feedbackUrl} external>
            <Trans i18nKey="browse-resources.redirect.feedback">Give feedback</Trans>
          </TextLink>
        </Stack>
      </Banner>
    </Box>
  );
}

function ReturnFeedback({ from }: { from: List }) {
  const [step, setStep] = useState<'ask' | 'thanks' | 'hidden'>(() => (getPreference('feedback') ? 'hidden' : 'ask'));
  const reported = useRef(false);

  useEffect(() => {
    if (step === 'ask' && !reported.current) {
      reported.current = true;
      rememberPreference('feedback', 'shown');
      reportInteraction('grafana_resources_redirect_feedback_shown', { from });
    }
  }, [from, step]);

  useEffect(() => {
    if (step !== 'thanks') {
      return;
    }
    const timeout = window.setTimeout(() => setStep('hidden'), 3000);
    return () => window.clearTimeout(timeout);
  }, [step]);

  if (step === 'hidden') {
    return null;
  }

  if (step === 'thanks') {
    return (
      <Box shrink={0} marginX={0.5} marginBottom={0.5}>
        <Banner compact variant="success">
          <Trans i18nKey="browse-resources.feedback.thanks">Thanks for helping improve Resources!</Trans>
        </Banner>
      </Box>
    );
  }

  const reasons = {
    missing_feature: t('browse-resources.feedback.missing', 'Missing feature'),
    hard_to_find: t('browse-resources.feedback.find', 'Couldn’t find something'),
    slow: t('browse-resources.feedback.slow', 'Too slow'),
    prefer_classic: t('browse-resources.feedback.layout', 'Prefer classic'),
    other: t('browse-resources.feedback.other', 'Other'),
  };

  return (
    <Box shrink={0} marginX={0.5} marginBottom={0.5}>
      <Banner
        variant="neutral"
        icon="comment-alt"
        title={t('browse-resources.feedback.question', 'Why did you switch back?')}
        buttonContent={t('browse-resources.feedback.skip', 'Skip')}
        onRemove={() => setStep('hidden')}
      >
        <Box paddingTop={0.5}>
          <Stack wrap="wrap" gap={1}>
            {Object.entries(reasons).map(([reason, label]) => (
              <Button
                key={reason}
                variant="secondary"
                onClick={() => {
                  setStep('thanks');
                  reportInteraction('grafana_resources_redirect_feedback_submitted', { from, reason });
                }}
              >
                {label}
              </Button>
            ))}
          </Stack>
        </Box>
      </Banner>
    </Box>
  );
}
