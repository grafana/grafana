import { useSyncExternalStore } from 'react';

import { locationService } from './LocationService';

type SettingsHostPredicate = (pathname: string) => boolean;

let predicate: SettingsHostPredicate | undefined;

/**
 * Lets Grafana say which pages it shows inside its settings, so it is not part of the public API.
 *
 * @internal
 */
export function registerSettingsHost(next: SettingsHostPredicate | undefined) {
  predicate = next;
}

/**
 * Whether a page is shown inside Grafana's unified settings, with the settings navigation beside it. A plugin that
 * draws a navigation of its own for its settings pages can leave it out when this is true.
 * False where Grafana does not host the page, and for any Grafana version without unified settings.
 *
 * @param pathname - the path to ask about, without the sub path Grafana is served from. Defaults to the current one.
 * @alpha
 */
export function isHostedInSettings(pathname: string = locationService.getLocation().pathname): boolean {
  return predicate?.(pathname) ?? false;
}

function subscribe(onChange: () => void) {
  const subscription = locationService.getLocationObservable().subscribe(onChange);
  return () => subscription.unsubscribe();
}

/**
 * Hook form of {@link isHostedInSettings} for the current location; renders again when the location changes.
 *
 * @alpha
 */
export function useIsHostedInSettings(): boolean {
  return useSyncExternalStore(subscribe, () => isHostedInSettings());
}
