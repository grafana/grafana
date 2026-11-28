import { type SettingsDestination } from '../types';

let destinations: SettingsDestination[] = [];

/**
 * What the nav tree is built from. Kept apart from the code that computes it so that the main bundle, which
 * builds the tree, carries this and not the manifest: preloadSettingsHub fills it before boot builds the tree.
 */
export function getPreloadedDestinations(): SettingsDestination[] {
  return destinations;
}

export function setPreloadedDestinations(next: SettingsDestination[]) {
  destinations = next;
}
