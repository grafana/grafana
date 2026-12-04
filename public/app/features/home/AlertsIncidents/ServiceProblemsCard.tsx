import { isTruthy } from '@grafana/data';
import { t } from '@grafana/i18n';
import { Text, Tooltip } from '@grafana/ui';
import { SeverityBars } from 'app/features/alerting/unified/triage/scene/filters/SeverityBars';
import { canonicalSeverity } from 'app/features/alerting/unified/triage/scene/filters/severity';
import { ListRow } from 'app/plugins/panel/dashlist/ListRow';

import { AllClearGrot, SummaryCard } from './SummaryCard';
import { type ServiceWithProblems, useServiceProblems } from './useServiceProblems';

// The Knowledge Graph's own severities; an insight has no other.
function severityLabel(severity: string): string {
  switch (severity) {
    case 'critical':
      return t('home.service-problems-card.severity-critical', 'Critical');
    case 'warning':
      return t('home.service-problems-card.severity-warning', 'Warning');
    case 'info':
      return t('home.service-problems-card.severity-info', 'Info');
    default:
      return t('home.service-problems-card.severity-unknown', 'Unknown');
  }
}

// Names the worst insight and counts the rest: the row has no room for a list.
function insightsSummary([worst, ...others]: string[]): string {
  return others.length > 0 ? `${worst} +${others.length}` : worst;
}

const serviceKey = ({ name, scope }: ServiceWithProblems) => [name, scope.env, scope.site, scope.namespace].join('\n');

/**
 * The "Service problems" list: the services with failure, error or saturation insights in the
 * namespaces the viewed team owns, or the user's teams. Mounting it starts the search, so it
 * costs nothing while another tab is open.
 */
export function ServiceProblemsCard() {
  const { services, loading, error, refetch } = useServiceProblems();

  return (
    <SummaryCard
      loading={loading}
      error={
        error
          ? { title: t('home.service-problems-card.error-title', 'Could not load service problems'), onRetry: refetch }
          : undefined
      }
      emptyMessage={t(
        'home.service-problems-card.empty',
        "All clear! No service in your teams' namespaces had a failure, error or saturation insight in the last hour."
      )}
      emptyImage={<AllClearGrot />}
      items={services}
      getItemKey={serviceKey}
      renderItem={(service) => {
        const severity = severityLabel(service.severity);
        return (
          <ListRow
            title={service.name}
            subtitle={[service.scope.namespace, service.scope.env, service.scope.site].filter(isTruthy).join(' · ')}
            prefix={
              <Tooltip content={severity}>
                <span>
                  <SeverityBars level={canonicalSeverity(service.severity)} />
                  <span className="sr-only">{severity}</span>
                </span>
              </Tooltip>
            }
            trailing={
              <Text variant="bodySmall" color="secondary">
                {insightsSummary(service.insights)}
              </Text>
            }
            href={service.href}
          />
        );
      }}
    />
  );
}
