import { type ConvertAlertmanagerResponse, type MergeStats } from '@grafana/alerting/convert';

import type { DryRunState, DryRunValidationResult, PromoteStatsSummary } from './types';

/**
 * Summarize the per-type merge stats from a promote (dry-run or real) into counts
 * for display on the review screen.
 */
export function summarizeMergeStats(stats: MergeStats | undefined): PromoteStatsSummary {
  return {
    route: Boolean(stats?.added_route),
    receivers: stats?.added_receivers?.length ?? 0,
    templates: stats?.added_templates?.length ?? 0,
    timeIntervals: stats?.added_time_intervals?.length ?? 0,
    inhibitionRules: stats?.added_inhibition_rules?.length ?? 0,
  };
}

/**
 * Parse the backend ConvertAlertmanagerResponse into a UI-friendly DryRunValidationResult.
 */
export function parseDryRunResponse(response: ConvertAlertmanagerResponse): DryRunValidationResult {
  const renamedReceivers = Object.entries(response.rename_resources?.receivers ?? {}).map(
    ([originalName, newName]) => ({ originalName, newName })
  );
  const renamedTimeIntervals = Object.entries(response.rename_resources?.time_intervals ?? {}).map(
    ([originalName, newName]) => ({ originalName, newName })
  );

  return {
    valid: response.status === 'success',
    error: response.error,
    renamedReceivers,
    renamedTimeIntervals,
    stats: response.stats ? summarizeMergeStats(response.stats) : undefined,
  };
}

/**
 * Combine the dry-run mutation's cached data with any error into a single UI result.
 * A pre-run failure (e.g. a template conflict) sets an error while the previous
 * successful response is still cached, so the error must take precedence over the
 * stale data — otherwise the review step would report the config as ready to import.
 */
export function deriveDryRunResult(
  dryRunData: DryRunValidationResult | undefined,
  dryRunError: string | undefined
): DryRunValidationResult | undefined {
  if (dryRunError) {
    return { valid: false, error: dryRunError, renamedReceivers: [], renamedTimeIntervals: [], stats: undefined };
  }
  if (dryRunData) {
    return dryRunData;
  }
  return undefined;
}

/** Derives the UI-facing dry-run state from a mutation's async state (isLoading/result/error). */
export function deriveDryRunState(
  isLoading: boolean,
  result: DryRunValidationResult | undefined,
  error: string | undefined
): DryRunState {
  if (isLoading) {
    return 'loading';
  }
  if (error || (result && !result.valid)) {
    return 'error';
  }
  if (result?.valid) {
    const hasRenames = result.renamedReceivers.length > 0 || result.renamedTimeIntervals.length > 0;
    return hasRenames ? 'warning' : 'success';
  }
  return 'idle';
}
