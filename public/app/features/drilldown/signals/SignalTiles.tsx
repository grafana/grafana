import { css } from '@emotion/css';

import { type GrafanaTheme2, type IconName } from '@grafana/data';
import { t, Trans } from '@grafana/i18n';
import { Icon, LinkButton, Stack, Text, useStyles2 } from '@grafana/ui';

import { SIGNAL_APP_IDS, type SignalApp } from '../services/serviceLinks';

// Where each app opens with no service. It picks its own datasource and time range.
const APP_PATHS: Record<SignalApp, string> = {
  traces: '/explore',
  metrics: '/drilldown',
  logs: '/explore',
  profiles: '/explore',
};

const ICONS: Record<SignalApp, IconName> = {
  traces: 'gf-traces',
  metrics: 'gf-prometheus',
  logs: 'gf-logs',
  profiles: 'fire',
};

const ORDER: readonly SignalApp[] = ['traces', 'metrics', 'logs', 'profiles'];

function getTexts(): Record<SignalApp, { title: string; description: string; open: string }> {
  return {
    traces: {
      title: t('drilldown.signals.traces-title', 'Traces'),
      description: t('drilldown.signals.traces-description', 'Find slow and failing requests across services.'),
      open: t('drilldown.signals.traces-open', 'View all traces'),
    },
    metrics: {
      title: t('drilldown.signals.metrics-title', 'Metrics'),
      description: t('drilldown.signals.metrics-description', 'Browse every metric by label, no PromQL needed.'),
      open: t('drilldown.signals.metrics-open', 'View all metrics'),
    },
    logs: {
      title: t('drilldown.signals.logs-title', 'Logs'),
      description: t('drilldown.signals.logs-description', 'See log volume and patterns for each service.'),
      open: t('drilldown.signals.logs-open', 'View all logs'),
    },
    profiles: {
      title: t('drilldown.signals.profiles-title', 'Profiles'),
      description: t('drilldown.signals.profiles-description', 'See which function burns the CPU or memory.'),
      open: t('drilldown.signals.profiles-open', 'View all profiles'),
    },
  };
}

/**
 * Four ways into the drilldown apps with no service chosen. It does not depend on the Knowledge Graph or the
 * Assistant, so it shows on every stack.
 */
export function SignalTiles() {
  const styles = useStyles2(getStyles);
  const texts = getTexts();

  return (
    <section>
      <Stack direction="column" gap={2}>
        <Text element="h2" variant="h3">
          <Trans i18nKey="drilldown.signals.title">Start from a signal</Trans>
        </Text>
        <div className={styles.grid}>
          {ORDER.map((app) => (
            <div key={app} className={styles.tile}>
              <Stack gap={1} alignItems="center">
                <Icon name={ICONS[app]} />
                <Text weight="medium">{texts[app].title}</Text>
              </Stack>
              <Text variant="bodySmall" color="secondary">
                {texts[app].description}
              </Text>
              <div className={styles.action}>
                <LinkButton href={`/a/${SIGNAL_APP_IDS[app]}${APP_PATHS[app]}`} size="sm" variant="secondary">
                  {texts[app].open}
                </LinkButton>
              </div>
            </div>
          ))}
        </div>
      </Stack>
    </section>
  );
}

const getStyles = (theme: GrafanaTheme2) => ({
  grid: css({
    display: 'grid',
    gap: theme.spacing(2),
    gridTemplateColumns: 'repeat(auto-fit, minmax(200px, 1fr))',
  }),
  tile: css({
    display: 'flex',
    flexDirection: 'column',
    alignItems: 'flex-start',
    gap: theme.spacing(1),
    padding: theme.spacing(2),
    background: theme.colors.background.primary,
    border: `1px solid ${theme.colors.border.weak}`,
    borderRadius: theme.shape.radius.default,
  }),
  // Pinned to the bottom, so the links of tiles with texts of different lengths sit on one line.
  action: css({
    marginTop: 'auto',
    paddingTop: theme.spacing(1),
  }),
});
