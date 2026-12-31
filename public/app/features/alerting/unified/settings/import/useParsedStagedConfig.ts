import { useMemo } from 'react';

import { type AlertmanagerConfig } from 'app/plugins/datasource/alertmanager/types';

import {
  type StagedExtraConfig,
  getTimeIntervalNames,
  parseStagedAlertmanagerConfig,
  resolveMergedNames,
  summarizeStagedConfig,
} from './stagedConfig';

/**
 * Parses the staged config and works out the names its resources get once merged into the live one.
 * Returns `undefined` when the config can't be parsed.
 */
export function useParsedStagedConfig(stagedConfig: StagedExtraConfig, liveConfig?: AlertmanagerConfig) {
  const { alertmanager_config, template_files, identifier } = stagedConfig;

  return useMemo(() => {
    const config = parseStagedAlertmanagerConfig(alertmanager_config);
    if (!config) {
      return undefined;
    }

    const summary = summarizeStagedConfig(config, template_files);

    // Link targets, which are the post-merge names — they differ from the labels shown (the staged config's
    // own names) whenever a staged resource collides with a live one.
    return {
      config,
      summary,
      receiverLinkNames: resolveMergedNames(
        summary.receivers,
        (liveConfig?.receivers ?? []).map((receiver) => receiver.name),
        identifier
      ),
      timeIntervalLinkNames: resolveMergedNames(
        summary.timeIntervals,
        liveConfig ? getTimeIntervalNames(liveConfig) : [],
        identifier
      ),
    };
  }, [alertmanager_config, template_files, identifier, liveConfig]);
}
