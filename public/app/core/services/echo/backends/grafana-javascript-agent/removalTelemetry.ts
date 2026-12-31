import { type Faro } from '@grafana/faro-core';
import { FlagKeys, getFeatureFlagClient } from '@grafana/runtime/internal';
import { setRemovalUsageReporter } from '@grafana/ui/internal';

export function initRemovalTelemetry(faro: Pick<Faro['api'], 'pushEvent'>, build: string) {
  if (!getFeatureFlagClient().getBooleanValue(FlagKeys.GrafanaDeprecationsV14, false)) {
    setRemovalUsageReporter(undefined);
    return;
  }

  const seen = new Set<string>();
  setRemovalUsageReporter((api, meta) => {
    const key = JSON.stringify([api, meta?.id]);
    if (seen.has(key)) {
      return;
    }

    seen.add(key);
    faro.pushEvent('grafana_removal_usage', {
      api,
      build,
      targetMajor: '14',
      ...(meta && { pluginId: meta.id, pluginVersion: meta.info?.version }),
    });
  });
  faro.pushEvent('grafana_removal_coverage', { build, targetMajor: '14' });
}
