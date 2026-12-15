import { t, Trans } from '@grafana/i18n';
import { Alert, Badge, type BadgeColor, Button, Combobox, Dropdown, Menu, Stack, Text, useStyles2 } from '@grafana/ui';
import { useQueryParams } from 'app/core/hooks/useQueryParams';

import { signalLabels } from '../datasources/dataSources';
import { useDataSourceChoices } from '../datasources/useDataSourceChoices';
import { type PanelRange } from '../panels/panelClient';
import { getStyles } from '../recommendations/RecommendationsSection';
import { buildServiceLink, type SignalApp } from '../services/serviceLinks';
import { type ServiceTargets } from '../telemetry/useSignalTargets';

import { ALERTS_SOURCE_PARAM, alertsSource, fallbackChoices } from './fallbackParams';
import { type FiringAlert, GRAFANA_ALERTMANAGER } from './firingAlerts';
import { useAlertmanagerSources, useAlertTargets, useFiringAlerts } from './useFallbackAlerts';

export interface FallbackRecommendationsProps {
  range: PanelRange;
}

const SEVERITY_COLOR: Record<string, BadgeColor> = { critical: 'red', warning: 'orange', info: 'blue' };

function severityLabel(severity: string): string {
  switch (severity) {
    case 'critical':
      return t('drilldown.recommendations.severity-critical', 'Critical');
    case 'warning':
      return t('drilldown.recommendations.severity-warning', 'Warning');
    case 'info':
      return t('drilldown.recommendations.severity-info', 'Info');
    default:
      return severity;
  }
}

// The apps in the order of the signal tiles, each with the key its target has.
const APPS: ReadonlyArray<{ app: SignalApp; target: keyof ServiceTargets }> = [
  { app: 'metrics', target: 'metric' },
  { app: 'logs', target: 'log' },
  { app: 'traces', target: 'trace' },
  { app: 'profiles', target: 'profile' },
];

/** The links that open an app on the alert's service. An app whose target is not resolved has none. */
function linksOf(targets: ServiceTargets | undefined): Array<{ app: SignalApp; url: string }> {
  return APPS.flatMap(({ app, target }) => {
    const found = targets?.[target];
    return found?.status === 'resolved' ? [{ app, url: buildServiceLink(app, found) }] : [];
  });
}

/**
 * The recommendations when there is no Knowledge Graph: the most urgent firing alerts of an Alertmanager that name a
 * service, each with a menu that opens a drilldown app on that service. The Alertmanager is chosen in the URL, and is
 * Grafana's own by default.
 */
export function FallbackRecommendations({ range }: FallbackRecommendationsProps) {
  const styles = useStyles2(getStyles);
  const [query, updateQuery] = useQueryParams();
  const datasourceChoices = useDataSourceChoices();
  const source = alertsSource(query);
  const { labels } = fallbackChoices(query);
  const sources = useAlertmanagerSources(t('drilldown.fallback.alerts-grafana', 'Grafana'));
  const state = useFiringAlerts(source);
  const alerts = state.status === 'ready' ? state.alerts : NO_ALERTS;
  const targets = useAlertTargets({ alerts, range, labels, datasourceChoices });
  const names = signalLabels();

  return (
    <section className={styles.section} aria-labelledby="drilldown-fallback-recommendations-title">
      <div className={styles.header}>
        <Stack gap={1} alignItems="center" justifyContent="space-between" wrap="wrap">
          <Stack gap={1} alignItems="baseline" wrap="wrap">
            <Text element="h2" variant="h4" weight="medium" id="drilldown-fallback-recommendations-title">
              <Trans i18nKey="drilldown.recommendations.title">Recommendations</Trans>
            </Text>
            {state.status === 'ready' && (
              <Text variant="bodySmall" color="secondary">
                {t('drilldown.fallback.alerts-count', '', {
                  count: state.total,
                  defaultValue_one: '{{count}} firing alert names a service',
                  defaultValue_other: '{{count}} firing alerts name a service',
                })}
              </Text>
            )}
          </Stack>
          <Combobox
            aria-label={t('drilldown.fallback.alerts-source-label', 'Alertmanager to read alerts from')}
            width={30}
            value={source}
            options={sources}
            onChange={(option) =>
              updateQuery({ [ALERTS_SOURCE_PARAM]: option.value === GRAFANA_ALERTMANAGER ? null : option.value })
            }
          />
        </Stack>
        <Text variant="bodySmall" color="secondary">
          <Trans i18nKey="drilldown.fallback.alerts-subtitle">
            The most urgent firing alerts that name a service. Open one in a drilldown app.
          </Trans>
        </Text>
      </div>

      {state.status === 'error' && (
        <Alert severity="error" title={t('drilldown.fallback.alerts-error-title', 'Could not load the alerts')}>
          {state.message}
        </Alert>
      )}
      {state.status === 'ready' && state.alerts.length === 0 && (
        <div className={styles.empty}>
          <Text color="secondary">
            <Trans i18nKey="drilldown.fallback.alerts-empty">No firing alert names a service right now.</Trans>
          </Text>
        </div>
      )}
      {state.status === 'ready' && state.alerts.length > 0 && (
        <ul className={styles.list}>
          {state.alerts.map((alert) => (
            <AlertRow
              key={alert.fingerprint}
              alert={alert}
              links={linksOf(targets.get(alert.fingerprint))}
              appNames={names}
            />
          ))}
        </ul>
      )}
    </section>
  );
}

const NO_ALERTS: readonly FiringAlert[] = [];

function AlertRow({
  alert,
  links,
  appNames,
}: {
  alert: FiringAlert;
  links: Array<{ app: SignalApp; url: string }>;
  appNames: Record<SignalApp, string>;
}) {
  const styles = useStyles2(getStyles);

  return (
    <li className={styles.row}>
      <div className={styles.details}>
        <div className={styles.title}>
          {alert.severity && SEVERITY_COLOR[alert.severity] && (
            <Badge
              className={styles.badge}
              color={SEVERITY_COLOR[alert.severity]}
              text={severityLabel(alert.severity)}
            />
          )}
          <span className={styles.titleText}>
            <Text weight="medium">{alert.alertname}</Text>
          </span>
        </div>
        <Text variant="bodySmall" color="secondary">
          {[alert.service, alert.namespace, alert.cluster].filter((part): part is string => Boolean(part)).join(' · ')}
        </Text>
        {alert.summary && (
          <Text variant="bodySmall" color="secondary">
            {alert.summary}
          </Text>
        )}
      </div>
      {links.length > 0 && (
        <Dropdown
          placement="bottom-end"
          overlay={
            <Menu>
              {links.map(({ app, url }) => (
                <Menu.Item key={app} label={appNames[app]} url={url} />
              ))}
            </Menu>
          }
        >
          <Button
            size="sm"
            variant="secondary"
            fill="text"
            icon="arrow-right"
            aria-label={t('drilldown.fallback.alerts-open-aria', 'Open {{alert}} on {{service}} in a drilldown app', {
              alert: alert.alertname,
              service: alert.service,
            })}
          >
            <Trans i18nKey="drilldown.fallback.alerts-open">Open</Trans>
          </Button>
        </Dropdown>
      )}
    </li>
  );
}
