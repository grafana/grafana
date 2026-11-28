import { useMemo } from 'react';

import { getAppPluginMetasSync } from '@grafana/runtime/internal';

import { type SettingsDestination } from '../types';

import { buildDestinations } from './destinations';
import { SETTINGS_MANIFEST } from './manifest';

/**
 * The destinations behind the hub's pages, from the app plugin metas boot already loaded. Built here rather than
 * read from the boot result, so a boot that could not prepare the hub still serves its pages.
 */
export function useSettingsDestinations(): SettingsDestination[] {
  return useMemo(() => buildDestinations({ manifest: SETTINGS_MANIFEST, apps: getAppPluginMetasSync() }), []);
}
