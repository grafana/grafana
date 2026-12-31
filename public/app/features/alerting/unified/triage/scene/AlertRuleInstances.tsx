import { useEffect, useMemo } from 'react';
import Skeleton from 'react-loading-skeleton';

import { type DataFrame, type Labels, findCommonLabels } from '@grafana/data';
import { Trans } from '@grafana/i18n';
import { useQueryRunner } from '@grafana/scenes-react';
import { Box } from '@grafana/ui';

import { GenericRow } from '../rows/GenericRow';

import { alertStateFrameOrder } from './dataFrameUtils';
import { alertRuleInstancesQuery } from './queries';
import { useQueryFilter } from './utils';

export function extractInstancesFromData(series: DataFrame[] | undefined) {
  if (!series) {
    return [];
  }

  // 1. Group series by labels, ignoring alertstate
  const groups = new Map<string, { key: string; labels: Labels; series: DataFrame[] }>();
  series.forEach((series) => {
    const valueField = series.fields.find((f) => f.type !== 'time');
    if (!valueField) {
      return;
    }

    const { alertstate: _alertstate, ...keyLabels } = valueField.labels ?? {};
    const key = JSON.stringify(keyLabels);

    if (!groups.has(key)) {
      groups.set(key, { key, labels: keyLabels, series: [] });
    }
    groups.get(key)!.series.push(series);
  });

  return Array.from(groups.values()).map((instance) => ({
    ...instance,
    series: instance.series.slice().sort(alertStateFrameOrder),
  }));
}

export interface RuleInstances {
  instances: ReturnType<typeof extractInstancesFromData>;
  commonLabels: Labels;
}

type AlertRuleInstancesLoaderProps = {
  ruleKey: string;
  ruleUID: string;
  groupLabels: Record<string, string>;
  /** undefined while loading and once the loader unmounts, so collapsed rules don't keep their instances. */
  onChange: (ruleKey: string, instances: RuleInstances | undefined) => void;
};

/**
 * Runs the instance query of an expanded rule. It renders nothing and lives outside the virtualised list,
 * so the query keeps running while the rule's rows are scrolled out of view.
 */
export function AlertRuleInstancesLoader({ ruleKey, ruleUID, groupLabels, onChange }: AlertRuleInstancesLoaderProps) {
  const queryFilter = useQueryFilter();
  const queryRunner = useQueryRunner({ queries: [alertRuleInstancesQuery(ruleUID, queryFilter, groupLabels)] });

  const isLoading = !queryRunner.isDataReadyToDisplay();
  const series = queryRunner.useState().data?.series;

  // A refresh re-emits the previous series array while loading, so this only rebuilds on new data.
  const ruleInstances = useMemo(() => (isLoading ? undefined : toRuleInstances(series)), [isLoading, series]);

  useEffect(() => {
    onChange(ruleKey, ruleInstances);
    return () => onChange(ruleKey, undefined);
  }, [ruleKey, ruleInstances, onChange]);

  return null;
}

function toRuleInstances(series: DataFrame[] | undefined): RuleInstances {
  const instances = extractInstancesFromData(series);
  const commonLabels = instances.length === 1 ? {} : findCommonLabels(instances.map((instance) => instance.labels));
  return { instances, commonLabels };
}

export function NoInstancesRow({ width, ruleUID, depth }: { width: number; ruleUID: string; depth: number }) {
  return (
    <GenericRow
      width={width}
      title={
        <Trans i18nKey="alerting.triage.no-instances-found">No alert instances found for rule: {{ ruleUID }}</Trans>
      }
      depth={depth}
      showIndentBorder
    />
  );
}

export function GenericRowSkeleton({ width, depth }: { width: number; depth: number }) {
  return (
    <GenericRow
      width={width}
      title={
        <Box flex={1}>
          <Skeleton width="100%" />
        </Box>
      }
      depth={depth}
      content={<Skeleton width="100%" />}
    />
  );
}
