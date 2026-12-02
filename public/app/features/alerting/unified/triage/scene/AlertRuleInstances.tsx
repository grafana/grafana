import { useEffect } from 'react';
import Skeleton from 'react-loading-skeleton';

import { type DataFrame, type Labels, LoadingState, findCommonLabels } from '@grafana/data';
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
  const { data } = queryRunner.useState();

  useEffect(() => {
    if (isLoading) {
      onChange(ruleKey, undefined);
      return;
    }
    // A refresh first sets the previous series to Loading; rebuilding the same instances then is wasted work.
    if (data?.state === LoadingState.Loading) {
      return;
    }
    const instances = extractInstancesFromData(data?.series);
    const allSeriesLabels: Labels[] = instances.map((instance) => instance.labels);
    const commonLabels = allSeriesLabels.length === 1 ? {} : findCommonLabels(allSeriesLabels);
    onChange(ruleKey, { instances, commonLabels });
  }, [ruleKey, isLoading, data, onChange]);

  useEffect(() => () => onChange(ruleKey, undefined), [ruleKey, onChange]);

  return null;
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
