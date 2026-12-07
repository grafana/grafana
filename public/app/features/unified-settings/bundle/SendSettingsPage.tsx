import { css } from '@emotion/css';
import { useEffect, useState } from 'react';
import { useLocation } from 'react-router-dom-v5-compat';
import { useAsync } from 'react-use';

import { type GrafanaTheme2 } from '@grafana/data';
import { t } from '@grafana/i18n';
import { Alert, Button, LoadingPlaceholder, Stack, Text, useStyles2 } from '@grafana/ui';
import { Page } from 'app/core/components/Page/Page';
import { findNavById, pluginPageId } from 'app/core/navtree/utils';
import { contextSrv } from 'app/core/services/context_srv';
import { useSelector } from 'app/types/store';

import { readSettingsBundle } from './export';
import { BUNDLE_MESSAGE_TYPE } from './types';

/** The stacks that may exchange settings: https, or http on this machine */
export function isSecureOrLocal(url: URL): boolean {
  const local = url.hostname === 'localhost' || url.hostname === '127.0.0.1';
  return url.protocol === 'https:' || (url.protocol === 'http:' && local);
}

/**
 * The `to` parameter: the new stack's origin. Only a bare origin, so the one the admin confirms is exactly where the
 * settings go.
 */
export function parseTargetOrigin(value: string | null): string | undefined {
  if (!value) {
    return undefined;
  }
  try {
    const url = new URL(value);
    return isSecureOrLocal(url) && url.origin === value ? value : undefined;
  } catch {
    return undefined;
  }
}

// A click that lands as this window appears or comes to the front, such as the second half of a double-click on
// the page that opened it, must not send
const ARM_DELAY_MS = 1000;

/**
 * True once the window has been in front for ARM_DELAY_MS since `ready` with no click or key in that time; false
 * again whenever it loses focus. A burst of clicks then never ends on an enabled Send.
 */
function useArmed(ready: boolean): boolean {
  const [armed, setArmed] = useState(false);
  useEffect(() => {
    if (!ready) {
      return;
    }
    let timer: ReturnType<typeof setTimeout> | undefined;
    const arm = () => {
      clearTimeout(timer);
      timer = setTimeout(() => setArmed(true), ARM_DELAY_MS);
    };
    const disarm = () => {
      clearTimeout(timer);
      setArmed(false);
    };
    if (document.hasFocus()) {
      arm();
    }
    window.addEventListener('focus', arm);
    window.addEventListener('blur', disarm);
    // Before it is armed, input restarts the wait; once armed, it stays armed
    window.addEventListener('pointerdown', arm, true);
    window.addEventListener('keydown', arm, true);
    return () => {
      clearTimeout(timer);
      window.removeEventListener('focus', arm);
      window.removeEventListener('blur', disarm);
      window.removeEventListener('pointerdown', arm, true);
      window.removeEventListener('keydown', arm, true);
    };
  }, [ready]);
  return armed;
}

const noOpener = () =>
  t(
    'unified-settings.send.no-opener',
    'Start from Import settings › From another stack on the stack that should receive the settings. This page only sends to the window that opened it.'
  );

function findProblem(to: string | undefined): string | undefined {
  // A framed Send button could be clickjacked
  if (window.top !== window.self) {
    return t('unified-settings.send.framed', 'This page cannot run inside another page.');
  }
  if (!window.opener || window.opener.closed) {
    return noOpener();
  }
  if (!to) {
    return t('unified-settings.send.bad-target', 'The stack to send to must be an https address.');
  }
  // The hub reads the first organization's settings, whichever organization is current
  if (contextSrv.user.orgId !== 1) {
    return t(
      'unified-settings.send.other-org',
      'Only the first organization of a stack can send its settings for now. Switch to it and connect again.'
    );
  }
  return undefined;
}

/** `/admin/plugin-settings/send?to=<origin>`: runs in the pop-up that another stack's Import from another stack opens */
export function SendSettingsPage() {
  const { search } = useLocation();
  const to = parseTargetOrigin(new URLSearchParams(search).get('to'));
  const [problem, setProblem] = useState(() => findProblem(to));

  return (
    <Page navId="cfg" pageNav={{ text: t('unified-settings.send.title', 'Send settings to another stack') }}>
      <Page.Contents>
        <Stack direction="column" gap={2}>
          {problem || !to ? (
            <Alert severity="error" title={t('unified-settings.send.nothing-sent', 'Nothing was sent')}>
              {problem}
            </Alert>
          ) : (
            <SendConfirm to={to} onOpenerGone={() => setProblem(noOpener())} />
          )}
        </Stack>
      </Page.Contents>
    </Page>
  );
}

/** Nothing leaves before the admin has seen where it goes and what it holds */
function SendConfirm({ to, onOpenerGone }: { to: string; onOpenerGone: () => void }) {
  const styles = useStyles2(getStyles);
  const read = useAsync(readSettingsBundle, []);
  const navTree = useSelector((state) => state.navBarTree);
  const armed = useArmed(Boolean(read.value));

  if (read.error) {
    return (
      <Alert severity="error" title={t('unified-settings.send.read-failed', 'The settings could not be read')}>
        {read.error.message}
      </Alert>
    );
  }
  if (!read.value) {
    return <LoadingPlaceholder text={t('unified-settings.send.reading', 'Reading the settings of this stack')} />;
  }

  const { bundle } = read.value;
  const plugins = bundle.items.map((item) => {
    const pluginId = item.apiVersion.split('/')[0];
    return { pluginId, name: findNavById(navTree, pluginPageId(pluginId))?.text ?? pluginId };
  });

  const onSend = () => {
    if (!window.opener || window.opener.closed) {
      onOpenerGone();
      return;
    }
    window.opener.postMessage({ type: BUNDLE_MESSAGE_TYPE, bundle }, to);
    window.close();
  };

  return (
    <>
      <Text>
        {t(
          'unified-settings.send.intro',
          'The settings of these plugins go to {{origin}}. Secrets are never sent: you enter them on that stack.',
          { origin: to, interpolation: { escapeValue: false } }
        )}
      </Text>
      {plugins.length > 0 ? (
        <ul className={styles.list}>
          {plugins.map(({ pluginId, name }) => (
            <li key={pluginId}>{name}</li>
          ))}
        </ul>
      ) : (
        <Text color="secondary">{t('unified-settings.send.empty', 'No plugin has settings to send.')}</Text>
      )}
      {read.value.unreadable.length > 0 && (
        <Alert severity="warning" title={t('unified-settings.send.partial', 'Some settings are left out')}>
          {t('unified-settings.bundle.export-partial-body', 'Could not read the settings of: {{plugins}}', {
            plugins: read.value.unreadable.join(', '),
          })}
        </Alert>
      )}
      {read.value.legacyRead && (
        <Alert severity="warning" title={t('unified-settings.send.legacy-title', 'Values a manager set are included')}>
          {t(
            'unified-settings.send.legacy',
            'This stack reads plugin settings without knowing who set them, so values that provisioning or Grafana Cloud set are sent too.'
          )}
        </Alert>
      )}
      <Stack>
        <Button
          disabled={!armed || plugins.length === 0}
          // A click of a rapid run, which some browsers do not report to the wait while Send is disabled
          onClick={(event) => event.detail <= 1 && onSend()}
        >
          {t('unified-settings.send.send', 'Send settings to {{origin}}', {
            origin: to,
            interpolation: { escapeValue: false },
          })}
        </Button>
      </Stack>
    </>
  );
}

const getStyles = (theme: GrafanaTheme2) => ({
  list: css({ margin: 0, paddingLeft: theme.spacing(2) }),
});
