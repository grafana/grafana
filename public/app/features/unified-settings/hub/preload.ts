import { getAppPluginMetas } from '@grafana/runtime/internal';

import { getLoadedSettingsSummaries, loadSettingsSummaries } from './api';
import { isSettingsHubEnabled } from './enabled';
import { setPreloadedDestinations } from './preloaded';

// Boot waits for this, so a slow or wedged endpoint must cost the hub its schema entries and not the whole app
const PRELOAD_TIMEOUT_MS = 3000;

/**
 * Computes the hub's destinations before the store builds the nav tree: which apps are installed and which of
 * them declare settings. Failures and timeouts are swallowed, and the hub then lists what it has (the manifest).
 * The manifest is imported here, and only when the hub is on, so it stays out of the main bundle.
 */
export async function preloadSettingsHub(): Promise<void> {
  if (!isSettingsHubEnabled()) {
    return;
  }

  let timer: ReturnType<typeof setTimeout> | undefined;
  const timeout = new Promise<void>((resolve) => {
    timer = setTimeout(resolve, PRELOAD_TIMEOUT_MS);
  });
  try {
    const [{ buildDestinations }, { SETTINGS_MANIFEST }] = await Promise.all([
      import('./destinations'),
      import('./manifest'),
      Promise.race([Promise.all([getAppPluginMetas().catch(() => []), loadSettingsSummaries()]), timeout]),
    ]);
    setPreloadedDestinations(
      buildDestinations({ manifest: SETTINGS_MANIFEST, schemas: getLoadedSettingsSummaries() ?? [] })
    );
  } catch (error) {
    console.warn('[unified-settings] could not prepare the settings hub', error);
  } finally {
    clearTimeout(timer);
  }
}
