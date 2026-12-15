import { css } from '@emotion/css';
import { useState } from 'react';

import { useAssistant } from '@grafana/assistant';
import { type GrafanaTheme2 } from '@grafana/data';
import { t, Trans } from '@grafana/i18n';
import { Badge, type BadgeColor, Button, Icon, Pagination, Stack, Text, useStyles2 } from '@grafana/ui';

import { AssistantIcon } from '../assistant/AssistantIcon';
import { type AnalysisWindow, buildInsightRequest } from '../assistant/buildAssistantContext';
import { type KgSeverity } from '../kg/kgTypes';

import { type Recommendation } from './deriveRecommendations';

export interface RecommendationsSectionProps {
  /** Every recommendation, most urgent first. The section shows a page of them at a time. */
  recommendations: readonly Recommendation[];
  /** The window the page shows, which the Assistant analyzes. */
  range: AnalysisWindow;
}

const PAGE_SIZE = 3;

const SEVERITY_COLOR: Record<KgSeverity, BadgeColor> = { critical: 'red', warning: 'orange', info: 'blue' };

function severityLabel(severity: KgSeverity): string {
  switch (severity) {
    case 'critical':
      return t('drilldown.recommendations.severity-critical', 'Critical');
    case 'warning':
      return t('drilldown.recommendations.severity-warning', 'Warning');
    case 'info':
      return t('drilldown.recommendations.severity-info', 'Info');
  }
}

/**
 * The insights the Knowledge Graph holds on the services, most urgent first, as rows of three to a page. Each row
 * has a button that hands the insight to the Grafana Assistant. Without the Assistant the rows show with no button.
 */
export function RecommendationsSection({ recommendations, range }: RecommendationsSectionProps) {
  const styles = useStyles2(getStyles);
  const { isAvailable, openAssistant } = useAssistant();
  const [page, setPage] = useState(1);

  const canAnalyze = isAvailable && openAssistant != null;

  const numberOfPages = Math.max(1, Math.ceil(recommendations.length / PAGE_SIZE));
  // The list can shrink under the reader, so a page that no longer exists falls back to the last one.
  const currentPage = Math.min(page, numberOfPages);
  const visible = recommendations.slice((currentPage - 1) * PAGE_SIZE, currentPage * PAGE_SIZE);

  return (
    <section className={styles.section} aria-labelledby="drilldown-recommendations-title">
      <div className={styles.header}>
        <Stack gap={1} alignItems="center" justifyContent="space-between" wrap="wrap">
          <Stack gap={1} alignItems="baseline" wrap="wrap">
            <Text element="h2" variant="h4" weight="medium" id="drilldown-recommendations-title">
              <Trans i18nKey="drilldown.recommendations.title">Recommendations</Trans>
            </Text>
            <Text variant="bodySmall" color="secondary">
              {t('drilldown.recommendations.service-count', '', {
                count: recommendations.length,
                defaultValue_one: '{{count}} service',
                defaultValue_other: '{{count}} services',
              })}
            </Text>
          </Stack>
          <Pagination
            className={styles.pagination}
            currentPage={currentPage}
            numberOfPages={numberOfPages}
            onNavigate={setPage}
            hideWhenSinglePage
          />
        </Stack>
        <Stack gap={1} alignItems="center">
          {canAnalyze && <Icon name="ai-sparkle" size="sm" />}
          <Text variant="bodySmall" color="secondary">
            {canAnalyze ? (
              <Trans i18nKey="drilldown.recommendations.subtitle">
                Insights the Knowledge Graph holds on your services. Open one in Grafana Assistant to analyze it.
              </Trans>
            ) : (
              <Trans i18nKey="drilldown.recommendations.subtitle-no-assistant">
                Insights the Knowledge Graph holds on your services.
              </Trans>
            )}
          </Text>
        </Stack>
      </div>
      {recommendations.length === 0 ? (
        <div className={styles.empty}>
          <Text color="secondary">
            <Trans i18nKey="drilldown.recommendations.empty">No service has an insight to look at right now.</Trans>
          </Text>
        </div>
      ) : (
        <ul className={styles.list}>
          {visible.map(({ id, entity, insight, otherInsightCount }) => (
            <li key={id} className={styles.row}>
              <div className={styles.details}>
                <div className={styles.title}>
                  {insight.severity && (
                    <Badge
                      className={styles.badge}
                      color={SEVERITY_COLOR[insight.severity]}
                      text={severityLabel(insight.severity)}
                    />
                  )}
                  <span className={styles.titleText}>
                    <Text weight="medium">{insight.name}</Text>
                  </span>
                </div>
                <Text variant="bodySmall" color="secondary">
                  {[
                    entity.name,
                    entity.env,
                    entity.namespace,
                    otherInsightCount > 0
                      ? t('drilldown.recommendations.more-insights', '', {
                          count: otherInsightCount,
                          defaultValue_one: '{{count}} more insight',
                          defaultValue_other: '{{count}} more insights',
                        })
                      : undefined,
                  ]
                    .filter((item): item is string => Boolean(item))
                    .join(' · ')}
                </Text>
              </div>
              {canAnalyze && (
                <Button
                  size="sm"
                  variant="secondary"
                  fill="text"
                  icon={<AssistantIcon />}
                  aria-label={t(
                    'drilldown.recommendations.analyze-aria',
                    'Analyze {{insight}} on {{service}} with Assistant',
                    {
                      insight: insight.name,
                      service: entity.name,
                    }
                  )}
                  tooltip={t('drilldown.recommendations.analyze', 'Analyze with Grafana Assistant')}
                  onClick={() => openAssistant(buildInsightRequest(entity, insight, range))}
                />
              )}
            </li>
          ))}
        </ul>
      )}
    </section>
  );
}

export function getStyles(theme: GrafanaTheme2) {
  return {
    section: css({
      display: 'flex',
      flexDirection: 'column',
      gap: theme.spacing(1.5),
    }),
    header: css({
      display: 'flex',
      flexDirection: 'column',
      gap: theme.spacing(0.5),
    }),
    // The pager floats right by default, which a flex row ignores, so it takes the free space on its left instead.
    pagination: css({
      float: 'none',
      marginLeft: 'auto',
      flexShrink: 0,
    }),
    list: css({
      listStyle: 'none',
      display: 'flex',
      flexDirection: 'column',
      margin: 0,
      padding: 0,
    }),
    row: css({
      display: 'grid',
      gridTemplateColumns: 'minmax(0, 1fr) auto',
      alignItems: 'center',
      columnGap: theme.spacing(3),
      padding: theme.spacing(1.25, 1),
      borderBottom: `1px solid ${theme.colors.border.weak}`,
    }),
    details: css({
      minWidth: 0,
      display: 'flex',
      flexDirection: 'column',
      gap: theme.spacing(0.25),
    }),
    title: css({
      display: 'flex',
      alignItems: 'baseline',
      gap: theme.spacing(1),
    }),
    titleText: css({
      minWidth: 0,
      overflowWrap: 'anywhere',
    }),
    badge: css({
      flexShrink: 0,
      borderRadius: theme.shape.radius.sm,
    }),
    empty: css({
      padding: theme.spacing(2),
      border: `1px dashed ${theme.colors.border.weak}`,
      borderRadius: theme.shape.radius.default,
    }),
  };
}
