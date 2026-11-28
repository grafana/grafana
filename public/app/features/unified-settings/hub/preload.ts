import { getAppPluginMetas } from '@grafana/runtime/internal';

import { loadSettingsSummaries } from './api';
import { isSettingsHubEnabled } from './enabled';

// Boot waits for this, so a slow or wedged endpoint must cost the hub its schema entries and not the whole app
const PRELOAD_TIMEOUT_MS = 3000;

/**
 * Loads what the nav tree needs before the store builds it: which apps are installed, and the schema list.
 * Failures and timeouts are swallowed: the hub then lists its manifest entries only.
 */
export async function preloadSettingsHub(): Promise<void> {
  if (!isSettingsHubEnabled()) {
    return;
  }
  const timeout = new Promise<void>((resolve) => setTimeout(resolve, PRELOAD_TIMEOUT_MS));
  await Promise.race([Promise.all([getAppPluginMetas().catch(() => []), loadSettingsSummaries()]), timeout]);
}
