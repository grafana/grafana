import { locationUtil } from '@grafana/data';
import { getAppPluginMetas, registerSettingsHost } from '@grafana/runtime/internal';

import { type SettingsDestination } from '../types';

import { isSettingsHubEnabled } from './enabled';
import { setPreloadedDestinations } from './preloaded';

/**
 * Whether a path is one of the plugin pages the hub lists, or under one. The path boundary matters:
 * `/a/p/settings` hosts `/a/p/settings/x` and not `/a/p/settings-other`.
 */
export function hostedPathPredicate(destinations: SettingsDestination[]): (pathname: string) => boolean {
  const roots = destinations.flatMap((destination) =>
    destination.source.kind === 'link'
      ? [destination.source.url, ...(destination.paths ?? [])].map((url) =>
          locationUtil.stripBaseFromUrl(url).split(/[?#]/)[0].replace(/\/+$/, '')
        )
      : []
  );
  return (pathname) => roots.some((root) => root !== '' && (pathname === root || pathname.startsWith(`${root}/`)));
}

/**
 * Computes the hub's destinations before the store builds the nav tree, from the app plugin metas boot loads
 * anyway (each app's plugin.json `settings`) and the manifest: no request of its own. A failure costs the hub its
 * entries and not the boot. The manifest is imported here, and only when the hub is on, so it stays out of the
 * main bundle.
 */
export async function preloadSettingsHub(): Promise<void> {
  if (!isSettingsHubEnabled()) {
    return;
  }

  try {
    const [{ buildDestinations }, { SETTINGS_MANIFEST }, apps] = await Promise.all([
      import('./destinations'),
      import('./manifest'),
      getAppPluginMetas().catch(() => []),
    ]);
    const destinations = buildDestinations({ manifest: SETTINGS_MANIFEST, apps });
    setPreloadedDestinations(destinations);
    registerSettingsHost(hostedPathPredicate(destinations));
  } catch (error) {
    console.warn('[unified-settings] could not prepare the settings hub', error);
  }
}
